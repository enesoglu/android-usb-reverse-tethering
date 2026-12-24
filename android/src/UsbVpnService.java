package dev.usbreverse.lab;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Intent;
import android.net.VpnService;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.system.StructPollfd;
import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.Closeable;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.UncheckedIOException;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.util.concurrent.atomic.AtomicLong;

/** Owns the user-approved VPN and a protected, authenticated USB loopback tunnel. */
public final class UsbVpnService extends VpnService {
    private static final int TCP_QUICKACK = 12; // Linux UAPI, missing from Android's public OsConstants.
    private static final int NOTICE = 42;
    private static final int DOWNLINK_BUFFER = 512 * 1024;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private Session current;
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            Session session = current;
            if (session != null) {
                String text = getString(R.string.notification_traffic_format, session.up.get(), session.down.get(), session.drops.get());
                getSharedPreferences("status",MODE_PRIVATE).edit().putLong("tun_drops",session.drops.get()).putLong("up_packets",session.up.get()).putLong("down_packets",session.down.get()).apply();
                ((NotificationManager) getSystemService(NOTIFICATION_SERVICE)).notify(NOTICE, notification(text));
                handler.postDelayed(this, 2000);
            }
        }
    };

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if(intent==null){stopSelf();return START_NOT_STICKY;}
        if(ConnectionPolicy.isStop(intent.getAction())){
            if(ConnectionPolicy.isUserStop(intent.getAction()))getSharedPreferences("secure_connection",MODE_PRIVATE).edit().putBoolean("manual_stop",true).apply();
            Session previous=current;
            if (previous == null) {
                finishStop(startId);
            } else {
                new Thread(() -> {
                    previous.userStop();
                    previous.close();
                    handler.post(() -> finishStop(startId));
                }, "usb-user-stop").start();
                handler.postDelayed(() -> {
                    previous.close();
                    finishStop(startId);
                }, 750);
            }
            return START_NOT_STICKY;
        }
        ConnectionConfig config;
        try{config=ConnectionConfig.load(this);}catch(Exception error){stopSelf();return START_NOT_STICKY;}
        if(current!=null)current.close();
        NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        manager.createNotificationChannel(new NotificationChannel("usb", getString(R.string.notification_channel_name), NotificationManager.IMPORTANCE_LOW));
        startForeground(NOTICE, notification(getString(R.string.notification_connecting)));
        getSharedPreferences("status", MODE_PRIVATE).edit().putString("state", "connecting").remove("last_error").apply();
        Session session = new Session(config);
        current = session;
        handler.removeCallbacks(refresh);
        handler.post(refresh);
        new Thread(() -> runSession(session, startId), "usb-vpn-download").start();
        return START_NOT_STICKY;
    }

    private void finishStop(int startId) {
        if (!stopSelfResult(startId)) return;
        current = null;
        android.content.SharedPreferences status = getSharedPreferences("status", MODE_PRIVATE);
        // A setup error outlives a stop; only a real session state becomes disconnected.
        if (!"configuration_error".equals(status.getString("state", ""))) {
            status.edit().putString("state", "disconnected").apply();
        }
        handler.removeCallbacks(refresh);
        stopForeground(STOP_FOREGROUND_REMOVE);
    }

    private Notification notification(String text) {
        Intent stop = new Intent(this, UsbVpnService.class).setAction("stop");
        PendingIntent action = PendingIntent.getService(this, 0, stop, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        return new Notification.Builder(this, "usb").setContentTitle(getApplicationInfo().loadLabel(getPackageManager()))
            .setContentText(text).setSmallIcon(android.R.drawable.stat_sys_upload_done)
            .setOngoing(true).addAction(new Notification.Action.Builder(null, getString(R.string.notification_disconnect), action).build()).build();
    }

    private void runSession(Session session, int startId) {
        try {
            // Keep latency-sensitive VPN work ahead of ordinary background work.
            android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_DISPLAY);
            Socket socket = new Socket();
            session.socket = socket;
            if (session.closed) return;
            session.phase = "protect";
            socket.bind(new InetSocketAddress(0));
            if (!protect(socket)) throw new IOException("cannot protect USB transport");
            session.phase = "connect";
            socket.connect(new InetSocketAddress("127.0.0.1", session.config.port), 10000);
            socket.setTcpNoDelay(true);
            try {
                session.quickAckSocket = ParcelFileDescriptor.fromSocket(socket);
            } catch (UncheckedIOException ignored) {
                // Continue with the platform TCP defaults if the descriptor cannot be duplicated.
            }
            socket.setSoTimeout(10000);
            session.phase="tls";
            socket=TunnelTLS.connect(socket,session.config);session.socket=socket;
            DataOutputStream networkOutput = new DataOutputStream(new BufferedOutputStream(socket.getOutputStream(), 65536));
            session.networkOutput=networkOutput;
            DataInputStream networkInput = new DataInputStream(new BufferedInputStream(socket.getInputStream(), 65536));
            session.phase = "handshake";
            boolean negotiate=session.config.mtu>1500;
            int protocol=negotiate?0x55525633:0x55525632;
            networkOutput.writeInt(protocol);
            for (int offset=0; offset<64; offset+=2) networkOutput.writeByte(Integer.parseInt(session.config.nonce.substring(offset, offset+2), 16));
            if(negotiate)networkOutput.writeShort(session.config.mtu);
            networkOutput.flush();
            if (networkInput.readInt() != protocol) throw new IOException("relay rejected tunnel");
            session.mtu=negotiate?networkInput.readUnsignedShort():1500;
            if(session.mtu<1500||session.mtu>session.config.mtu)throw new IOException("invalid negotiated MTU");
            socket.setSoTimeout(0);
            session.phase = "establish";
            Builder builder = new Builder().setSession(getApplicationInfo().loadLabel(getPackageManager()).toString()).setMtu(session.mtu)
                .addAddress("10.100.0.2", 32).addRoute("0.0.0.0", 0).addDnsServer(session.config.dns)
                .setBlocking(false);
            // With a private source address, Android prefers IPv4 for hosts that support both.
            // Without an IPv6 address and route, Android blocks IPv6 for apps in this VPN.
            if (session.config.ipv6) builder.addAddress("fd3c:8f1e:62d7::2", 128).addRoute("::", 0);
            ParcelFileDescriptor tun = builder.establish();
            if (tun == null) throw new IOException("VPN permission unavailable");
            session.tun = tun;
            session.input = new ParcelFileDescriptor.AutoCloseInputStream(ParcelFileDescriptor.dup(tun.getFileDescriptor()));
            session.output = new ParcelFileDescriptor.AutoCloseOutputStream(ParcelFileDescriptor.dup(tun.getFileDescriptor()));
            if (session.closed) return;
            ReceiveWindow window = new ReceiveWindow((data, length) -> writeTun(session, data, length));
            session.window = window;
            Thread upload = new Thread(() -> upload(session, networkOutput), "usb-vpn-upload");
            session.upload = upload;
            upload.start();
            session.phase = "transfer";
            handler.post(() -> {
                if (current == session && !session.closed) {
                    getSharedPreferences("status", MODE_PRIVATE).edit().putString("state", "connected").putString("phase", "transfer").apply();
                }
            });
            // Decrypting and TUN injection run on separate threads. On one thread they share a
            // core's time, and the USB socket stalls whenever the scheduler delays that thread.
            ByteRing ring = new ByteRing(DOWNLINK_BUFFER);
            session.ring = ring;
            if (session.closed) return;
            new Thread(() -> receive(session, networkInput, ring), "usb-vpn-receive").start();
            byte[] packet = new byte[session.mtu];
            while (!session.closed) {
                ring.readFully(packet, 0, 2);
                int size = (packet[0] & 255) << 8 | packet[1] & 255;
                if (size < 20 || size > packet.length) throw new IOException("invalid relay frame size");
                ring.readFully(packet, 0, size);
                int version = packet[0] >>> 4 & 15;
                if (version != 4 && !(version == 6 && session.config.ipv6)) throw new IOException("invalid relay IP version");
                window.fromRelay(packet, size);
            }
        } catch (Exception error) {
            reportFailure(session, error);
        } finally {
            session.close();
            handler.post(() -> {
                if (current == session) { current = null; handler.removeCallbacks(refresh); stopForeground(STOP_FOREGROUND_REMOVE); stopSelfResult(startId); }
            });
        }
    }

    private static void writeTun(Session session, byte[] packet, int size) throws IOException {
        try {
            session.output.write(packet, 0, size);
            session.down.incrementAndGet();
        } catch (IOException error) {
            if (error.getCause() instanceof ErrnoException && ((ErrnoException) error.getCause()).errno == OsConstants.EAGAIN) {
                session.drops.incrementAndGet();
            } else { throw error; }
        }
    }

    private void receive(Session session, DataInputStream input, ByteRing ring) {
        IOException failure = null;
        try {
            android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_DISPLAY);
            boolean quickAck = session.quickAckSocket != null;
            do {
                if (quickAck && input.available() == 0) {
                    try {
                        // Linux may restore delayed ACKs between reads. Small ADB replies then wait behind an ACK.
                        Os.setsockoptInt(session.quickAckSocket.getFileDescriptor(), OsConstants.IPPROTO_TCP, TCP_QUICKACK, 1);
                    } catch (ErrnoException ignored) {
                        quickAck = false;
                    }
                }
            } while (ring.fill(input));
        } catch (IOException error) {
            failure = error;
        } catch (RuntimeException error) {
            failure = new IOException("tunnel receive failed", error);
        } finally {
            // The writer drains what already arrived, then reports the failure.
            ring.close(failure);
        }
    }

    private void upload(Session session, DataOutputStream output) {
        try {
            android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_DISPLAY);
            byte[] packet = new byte[session.mtu];
            StructPollfd poll = new StructPollfd();
            poll.fd = session.input.getFD();
            poll.events = (short) OsConstants.POLLIN;
            StructPollfd[] polls = new StructPollfd[]{poll};
            while (!session.closed) {
                if (Os.poll(polls, 1000) <= 0) continue;
                if ((poll.revents & OsConstants.POLLIN) == 0) continue;
                // Drain only packets already ready; batching adds no waiting timer.
                synchronized (session.writeLock) {
                    for (int batch=0; batch<32; batch++) {
                        int size=session.input.read(packet);
                        if(size<0)return;
                        if(size>0){session.window.fromPhone(packet,size);output.writeShort(size);output.write(packet,0,size);session.up.incrementAndGet();}
                        if(Os.poll(polls,0)<=0 || (poll.revents & OsConstants.POLLIN)==0)break;
                    }
                    output.flush();
                }
            }
        } catch (Exception error) {
            reportFailure(session, error);
        } finally { session.close(); }
    }

    private void reportFailure(Session session, Exception error) {
        if (session.closed) return;
        String phase = session.phase;
        handler.post(() -> {
            if (current == session) {
                // Persist only the exception class, never destination addresses or user traffic.
                getSharedPreferences("status", MODE_PRIVATE).edit().putString("last_error", error.getClass().getSimpleName()).putString("phase", phase).putString("state", "failed").apply();
            }
        });
    }

    @Override public void onRevoke() { Session session=current;if(session!=null)new Thread(()->session.userStop(),"usb-revoked").start();stopSelf(); }
    @Override public void onDestroy() {
        Session session = current;
        current = null;
        if (session != null) session.close();
        android.content.SharedPreferences status = getSharedPreferences("status", MODE_PRIVATE);
        if (!"configuration_error".equals(status.getString("state", ""))) {
            status.edit().putString("state", "disconnected").apply();
        }
        handler.removeCallbacks(refresh);
        stopForeground(STOP_FOREGROUND_REMOVE);
        super.onDestroy();
    }

    private static final class Session {
        final ConnectionConfig config;
        final Object writeLock=new Object();
        volatile DataOutputStream networkOutput;
        volatile boolean closed;
        volatile String phase = "starting";
        volatile int mtu=1500;
        volatile Socket socket;
        volatile ParcelFileDescriptor quickAckSocket;
        volatile ParcelFileDescriptor tun;
        volatile FileInputStream input;
        volatile FileOutputStream output;
        volatile Thread upload;
        volatile ByteRing ring;
        volatile ReceiveWindow window;
        final AtomicLong up = new AtomicLong();
        final AtomicLong down = new AtomicLong();
        final AtomicLong drops = new AtomicLong();
        Session(ConnectionConfig config){this.config=config;}
        void userStop(){try{synchronized(writeLock){if(networkOutput!=null){networkOutput.writeShort(0);networkOutput.writeByte(1);networkOutput.flush();}}}catch(IOException ignored){}}
        synchronized void close() {
            closed = true;
            if (ring != null) ring.close(null);
            quiet(quickAckSocket); quiet(socket); quiet(input); quiet(output); quiet(tun);
        }
        private void quiet(Closeable resource) { if (resource != null) { try { resource.close(); } catch (IOException ignored) { } } }
    }
}
