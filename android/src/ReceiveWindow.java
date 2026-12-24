package dev.usbreverse.lab;

import java.io.IOException;
import java.util.ArrayDeque;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * Keeps downloads fast when Android gives apps a small TCP receive window.
 *
 * Without an active Wi-Fi or mobile network, Android limits every socket to about 110 KB.
 * One window per USB round trip then caps each connection. This class offers the relay a
 * larger window, holds the extra segments here, and passes them on as soon as the app's
 * real window opens. The memory it promises across all connections is bounded.
 */
public final class ReceiveWindow {
    public interface Tun { void write(byte[] packet, int size) throws IOException; }

    static final int TARGET = 512 * 1024;
    static final int BUDGET = 16 * 1024 * 1024;
    private static final int MAX_FLOWS = 1024;
    private static final int FIN = 1, SYN = 2, RST = 4, ACK = 16;

    private static final class Flow {
        int scale = -1;        // Window scale the phone offered, or -1 without the option.
        boolean relayScales;
        boolean open;          // The first ACK after the handshake was seen.
        int acked, right;      // Latest ACK and right edge of the app's real window.
        int offered;           // Right edge offered to the relay.
        int granted;           // Bytes offered beyond the real window.
        int passed;            // End of the data already written to the TUN.
        int relayAck;
        boolean timed;         // A timestamp was sent to Android.
        int time;              // Latest timestamp sent to Android.
        boolean finished;
        final ArrayDeque<byte[]> held = new ArrayDeque<>();
    }

    private final ConcurrentHashMap<Long, Flow> flows = new ConcurrentHashMap<>();
    private final AtomicInteger promised = new AtomicInteger();
    private final Tun tun;

    public ReceiveWindow(Tun tun) { this.tun = tun; }

    /** Inspects a packet from the phone and may enlarge the window it advertises. */
    public void fromPhone(byte[] p, int size) throws IOException {
        int tcp = tcpOffset(p, size);
        if (tcp < 0) return;
        int flags = p[tcp + 13];
        long key = key(p, 16, tcp + 2, tcp);
        if ((flags & SYN) != 0) {
            Flow flow = new Flow();
            flow.scale = windowScale(p, tcp);
            if (flows.size() >= MAX_FLOWS) prune();
            Flow old = flows.size() < MAX_FLOWS || flows.containsKey(key) ? flows.put(key, flow) : flows.remove(key);
            if (old != null) synchronized (old) { drop(old); }
            return;
        }
        Flow flow = flows.get(key);
        if (flow == null) return;
        synchronized (flow) {
            if ((flags & RST) != 0) { flows.remove(key, flow); drop(flow); return; }
            if ((flags & ACK) == 0 || !flow.relayScales) return;
            int ack = int32(p, tcp + 8);
            int right = ack + (int16(p, tcp + 14) << flow.scale);
            if (!flow.open) { flow.open = true; flow.acked = ack; flow.right = flow.offered = right; }
            if (ack - flow.acked > 0) flow.acked = ack;
            if (right - flow.right > 0) flow.right = right;
            if (flow.acked - flow.passed > 0) flow.passed = flow.acked;
            release(flow);
            offer(flow);
            int window = Math.min(65535, (flow.offered - ack) >> flow.scale);
            if (window > int16(p, tcp + 14)) {
                int sum = adjust(int16(p, tcp + 16), int16(p, tcp + 14), window);
                put16(p, tcp + 14, window);
                put16(p, tcp + 16, sum);
            }
            if (flow.finished && flow.held.isEmpty() && flow.acked - flow.passed >= 0) { flows.remove(key, flow); drop(flow); }
        }
    }

    /** Writes a packet from the relay to the TUN now, or once the app's window has room. */
    public void fromRelay(byte[] p, int size) throws IOException {
        int tcp = tcpOffset(p, size);
        Flow flow = tcp < 0 ? null : flows.get(key(p, 12, tcp, tcp + 2));
        if (flow == null) { tun.write(p, size); return; }
        boolean write;
        synchronized (flow) { write = accept(flow, p, size, tcp); }
        // Writing outside the lock keeps uploads from waiting for the TUN. Only this thread holds
        // data back, so nothing can overtake a packet that was accepted while no data was held.
        if (write) tun.write(p, size);
    }

    /** Returns true if the packet should be written now, or false if it was held, replaced or already written. */
    private boolean accept(Flow flow, byte[] p, int size, int tcp) throws IOException {
        int flags = p[tcp + 13];
        if ((flags & SYN) != 0) {
            flow.relayScales = flow.scale >= 0 && windowScale(p, tcp) >= 0;
            flow.passed = int32(p, tcp + 4) + 1;
            flow.relayAck = int32(p, tcp + 8);
            return true;
        }
        if ((flags & RST) != 0) {
            // Android ignores a reset beyond its window, so move it before the dropped data.
            if (!flow.held.isEmpty()) {
                int sum = adjust(int16(p, tcp + 16), int16(p, tcp + 4), flow.passed >>> 16);
                put16(p, tcp + 16, adjust(sum, int16(p, tcp + 6), flow.passed & 0xffff));
                put16(p, tcp + 4, flow.passed >>> 16);
                put16(p, tcp + 6, flow.passed);
            }
            drop(flow);
            flow.finished = true;
            return true;
        }
        int seq = int32(p, tcp + 4);
        int end = end(p, tcp, size);
        if (!flow.open || end - flow.passed <= 0 && end != seq || seq - flow.passed <= 0 && fits(flow, seq, end)) {
            // The next data in order, or a retransmission of data that was already passed on.
            if (flow.held.isEmpty()) { prepare(flow, p, tcp, end); return true; }
            pass(flow, p, size, tcp, end);
            release(flow);
            return false;
        }
        byte[] last = flow.held.peekLast();
        int next = last == null ? flow.passed : end(last, tcpOffset(last, last.length), last.length);
        if (end == seq) {
            if (flow.held.isEmpty()) { prepare(flow, p, tcp, end); return true; }
            acknowledge(flow, p, tcp, false);
            return false;
        }
        if (int32(p, tcp + 8) - flow.relayAck > 0) acknowledge(flow, p, tcp, false);
        if (end - (flags & FIN) - flow.offered > 0) return false; // Never hold more than was offered. A FIN may follow a full window.
        if (seq - next <= 0 && end - next > 0) {
            flow.held.add(java.util.Arrays.copyOf(p, size));
        } else if (end - next > 0) {
            return true; // A gap in the relay's data: leave recovery to TCP.
        } else if (seq - flow.passed <= 0) {
            // The relay resends the oldest held data, so a window update from Android may be lost. Ask again.
            acknowledge(flow, p, tcp, true);
        }
        release(flow);
        return false;
    }

    private boolean fits(Flow flow, int seq, int end) {
        // Android is waiting for exactly this data, so send it even if a tiny window cannot hold it all.
        return end - flow.right <= 0 || seq - flow.acked <= 0 && flow.right - seq > 0;
    }

    private void release(Flow flow) throws IOException {
        for (byte[] p; (p = flow.held.peek()) != null; ) {
            int tcp = tcpOffset(p, p.length);
            int end = end(p, tcp, p.length);
            if (end - flow.passed <= 0) { flow.held.remove(); continue; }
            if (!fits(flow, int32(p, tcp + 4), end)) return;
            flow.held.remove();
            pass(flow, p, p.length, tcp, end);
        }
    }

    private void pass(Flow flow, byte[] p, int size, int tcp, int end) throws IOException {
        prepare(flow, p, tcp, end);
        tun.write(p, size);
    }

    /** Records a packet that is about to be written, and brings its ACK and timestamp up to date. */
    private void prepare(Flow flow, byte[] p, int tcp, int end) {
        if (end - flow.passed > 0) flow.passed = end;
        if ((p[tcp + 13] & FIN) != 0) flow.finished = true;
        if (int32(p, tcp + 8) - flow.relayAck > 0) flow.relayAck = int32(p, tcp + 8);
        else if (flow.open) { // Android may reject held data whose ACK is far behind the latest one.
            int sum = adjust(int16(p, tcp + 16), int16(p, tcp + 8), flow.relayAck >>> 16);
            put16(p, tcp + 16, adjust(sum, int16(p, tcp + 10), flow.relayAck & 0xffff));
            put16(p, tcp + 8, flow.relayAck >>> 16);
            put16(p, tcp + 10, flow.relayAck);
        }
        refreshTime(flow, p, tcp);
    }

    /** Android rejects timestamps older than the latest one it accepted, which may be from a retransmission. */
    private static void refreshTime(Flow flow, byte[] p, int tcp) {
        int at = option(p, tcp, 8, 10) + 2;
        if (at < 2) return;
        int time = int32(p, at);
        if (!flow.timed || time - flow.time >= 0) { flow.timed = true; flow.time = time; return; }
        for (int i = 0; i < 4; i++) {
            // The checksum covers 16-bit words, and the option may start at an odd offset.
            int word = at + i - (at + i - tcp & 1), before = int16(p, word);
            p[at + i] = (byte) (flow.time >>> 24 - 8 * i);
            put16(p, tcp + 16, adjust(int16(p, tcp + 16), before, int16(p, word)));
        }
    }

    /**
     * Uploads must not wait for held download data, so their ACK goes ahead of it.
     * A probe repeats an old sequence number, which makes Android answer with its current window.
     */
    private void acknowledge(Flow flow, byte[] p, int tcp, boolean probe) throws IOException {
        int length = tcp + ((p[tcp + 12] >> 4 & 15) << 2);
        byte[] a = java.util.Arrays.copyOf(p, length);
        put16(a, 2, length);
        a[10] = a[11] = 0;
        put16(a, 10, ~fold(sum(a, 0, tcp)) & 0xffff);
        a[tcp + 13] = ACK;
        // The last segment may have overrun a tiny window and been lost, so stay inside the window.
        int seq = flow.passed - flow.right > 0 ? flow.right : flow.passed;
        if (probe) seq = flow.acked - 1;
        put16(a, tcp + 4, seq >>> 16);
        put16(a, tcp + 6, seq);
        a[tcp + 16] = a[tcp + 17] = 0;
        long total = sum(a, 12, 20) + 6 + (length - tcp) + sum(a, tcp, length);
        put16(a, tcp + 16, ~fold(total) & 0xffff);
        flow.relayAck = int32(a, tcp + 8);
        refreshTime(flow, a, tcp);
        tun.write(a, length);
    }

    private void offer(Flow flow) {
        int want = flow.acked + TARGET;
        if (want - flow.offered > 0) {
            int extra = Math.max(0, want - flow.right) - flow.granted;
            if (extra <= 0 || promised.get() + extra <= BUDGET) flow.offered = want;
        }
        if (flow.right - flow.offered > 0) flow.offered = flow.right;
        int granted = flow.offered - flow.right;
        promised.addAndGet(granted - flow.granted);
        flow.granted = granted;
    }

    private void drop(Flow flow) {
        flow.held.clear();
        promised.addAndGet(-flow.granted);
        flow.granted = 0;
        flow.open = false;
        flow.relayScales = false;
    }

    private void prune() {
        for (java.util.Map.Entry<Long, Flow> entry : flows.entrySet()) {
            Flow flow = entry.getValue();
            synchronized (flow) {
                if (flow.finished && flow.held.isEmpty() && flows.remove(entry.getKey(), flow)) drop(flow);
            }
        }
    }

    private static int tcpOffset(byte[] p, int size) {
        if (size < 40 || (p[0] >> 4 & 15) != 4 || p[9] != 6 || (int16(p, 6) & 0x3fff) != 0) return -1;
        int tcp = (p[0] & 15) << 2;
        return tcp >= 20 && size >= tcp + 20 && size >= tcp + ((p[tcp + 12] >> 4 & 15) << 2) ? tcp : -1;
    }

    private static int end(byte[] p, int tcp, int size) {
        return int32(p, tcp + 4) + size - tcp - ((p[tcp + 12] >> 4 & 15) << 2) + (p[tcp + 13] & FIN);
    }

    private static int windowScale(byte[] p, int tcp) {
        int at = option(p, tcp, 3, 3);
        return at < 0 ? -1 : Math.min(14, p[at + 2] & 255);
    }

    /** Finds a TCP option of the given kind and length, or returns -1. */
    private static int option(byte[] p, int tcp, int kind, int length) {
        int end = tcp + ((p[tcp + 12] >> 4 & 15) << 2);
        for (int i = tcp + 20; i < end; ) {
            if (p[i] == 0) break;
            if (p[i] == 1) { i++; continue; }
            if (i + 1 >= end || p[i + 1] < 2) break;
            if (p[i] == kind) return p[i + 1] == length && i + length <= end ? i : -1;
            i += p[i + 1];
        }
        return -1;
    }

    private static long key(byte[] p, int address, int remotePort, int localPort) {
        return (long) int32(p, address) << 32 | (long) int16(p, remotePort) << 16 | int16(p, localPort);
    }
    private static int int16(byte[] p, int i) { return (p[i] & 255) << 8 | p[i + 1] & 255; }
    private static int int32(byte[] p, int i) { return int16(p, i) << 16 | int16(p, i + 2); }
    private static void put16(byte[] p, int i, int v) { p[i] = (byte) (v >> 8); p[i + 1] = (byte) v; }
    private static long sum(byte[] p, int from, int to) {
        long total = 0;
        for (int i = from; i < to; i += 2) total += (p[i] & 255) << 8 | (i + 1 < to ? p[i + 1] & 255 : 0);
        return total;
    }
    private static int fold(long total) { while (total >> 16 != 0) total = (total & 0xffff) + (total >> 16); return (int) total; }
    /** RFC 1624 incremental checksum update for one 16-bit field. */
    private static int adjust(int sum, int before, int after) { return ~fold((~sum & 0xffff) + (~before & 0xffff) + after) & 0xffff; }
}
