import dev.usbreverse.lab.ReceiveWindow;
import java.io.IOException;
import java.util.ArrayDeque;
import java.util.Random;

/** Simulates a relay and an Android receiver with a small window on either side of ReceiveWindow. */
public final class ReceiveWindowTest {
    static final int SCALE = 9, MSS = 8960, FIN = 1, SYN = 2, RST = 4, ACK = 16;
    static void check(boolean ok, String message) { if (!ok) throw new AssertionError(message); }
    static int get16(byte[] p, int i) { return (p[i] & 255) << 8 | p[i + 1] & 255; }
    static int get32(byte[] p, int i) { return get16(p, i) << 16 | get16(p, i + 2); }
    static void put16(byte[] p, int i, int v) { p[i] = (byte) (v >> 8); p[i + 1] = (byte) v; }
    static void put32(byte[] p, int i, int v) { put16(p, i, v >>> 16); put16(p, i + 2, v); }
    static int checksum(byte[] p, int from, int to, long total) {
        for (int i = from; i < to; i += 2) total += (p[i] & 255) << 8 | (i + 1 < to ? p[i + 1] & 255 : 0);
        while (total >> 16 != 0) total = (total & 0xffff) + (total >> 16);
        return (int) total;
    }

    /** One TCP packet with a timestamp option, and a window scale option on SYN packets. */
    static byte[] packet(boolean down, int port, int seq, int ack, int flags, int window, int time, byte[] data, int length, boolean scale) {
        int options = (flags & SYN) != 0 && scale ? 16 : 12, size = 40 + options + length;
        byte[] p = new byte[size];
        p[0] = 0x45; put16(p, 2, size); p[8] = 64; p[9] = 6;
        put32(p, down ? 16 : 12, 0x0a640002); put32(p, down ? 12 : 16, 0x01010101);
        put16(p, 10, ~checksum(p, 0, 20, 0));
        put16(p, down ? 22 : 20, port); put16(p, down ? 20 : 22, 443);
        put32(p, 24, seq); put32(p, 28, ack);
        p[32] = (byte) ((20 + options) / 4 << 4); p[33] = (byte) flags; put16(p, 34, window);
        p[40] = 1; p[41] = 1; p[42] = 8; p[43] = 10; put32(p, 44, time);
        if (options == 16) { p[52] = 3; p[53] = 3; p[54] = SCALE; p[55] = 1; }
        if (length > 0) System.arraycopy(data, 0, p, 40 + options, length);
        put16(p, 36, ~checksum(p, 20, size, checksum(p, 12, 20, 6 + size - 20)));
        return p;
    }

    static final class Connection {
        final Random random; final int port, limit; final boolean scaled; final double loss;
        final ReceiveWindow window;
        int relayStart, relayNext, relayAcked, relayRight, total, clock = 1;
        int phoneNext, phoneRight, unread, phoneSeq = 5000, uploadAcked, lastTime, delivered, resets;
        boolean finished;
        Connection(ReceiveWindow[] shared, Random random, int port, int limit, int total, boolean scaled, double loss) {
            this.random = random; this.port = port; this.limit = limit; this.total = total; this.scaled = scaled; this.loss = loss;
            window = shared[0];
        }
        void open() throws IOException {
            relayStart = -20000 - random.nextInt(100000); // Sequence numbers wrap during the transfer.
            byte[] syn = packet(false, port, phoneSeq - 1, 0, SYN, 65535, clock, null, 0, true);
            window.fromPhone(syn, syn.length);
            byte[] reply = packet(true, port, relayStart - 1, phoneSeq, SYN | ACK, 65535, clock, null, 0, scaled);
            window.fromRelay(reply, reply.length);
            relayNext = relayAcked = relayRight = phoneNext = phoneRight = relayStart;
            acknowledge();
        }
        void acknowledge() throws IOException {
            int free = Math.max(0, limit - unread), field = Math.min(65535, scaled ? free >> SCALE : free);
            int right = phoneNext + (scaled ? field << SCALE : field);
            if (right - phoneRight > 0) phoneRight = right; else field = Math.min(65535, Math.max(0, scaled ? phoneRight - phoneNext >> SCALE : phoneRight - phoneNext));
            byte[] p = packet(false, port, phoneSeq, phoneNext, ACK, field, clock, null, 0, false);
            window.fromPhone(p, p.length);
            check(checksum(p, 20, p.length, checksum(p, 12, 20, 6 + p.length - 20)) == 0xffff, "uplink checksum");
            int offered = scaled ? get16(p, 34) << SCALE : get16(p, 34);
            check(get16(p, 34) >= field, "window was reduced");
            check(scaled ? offered <= Math.max(512 * 1024, limit) : offered == field, "window offer " + offered);
            relayAcked = get32(p, 28);
            if (relayAcked + offered - relayRight > 0) relayRight = relayAcked + offered;
        }
        void send(int seq, int length) throws IOException {
            byte[] data = new byte[length];
            for (int i = 0; i < length; i++) data[i] = (byte) ((seq - relayStart + i) * 31 >> 3);
            boolean last = seq + length - relayStart == total;
            byte[] p = packet(true, port, seq, phoneSeq, ACK | (last ? FIN : 0), 1000, ++clock, data, length, false);
            window.fromRelay(p, p.length);
        }
        /** Android's side of the TUN: strict about order, window, checksums and timestamps. */
        void receive(byte[] p, int size) {
            check(checksum(p, 0, 20, 0) == 0xffff && get16(p, 2) == size, "IP header");
            check(checksum(p, 20, size, checksum(p, 12, 20, 6 + size - 20)) == 0xffff, "downlink checksum");
            if ((p[33] & RST) != 0) { check(get32(p, 24) == phoneNext, "Android would ignore this reset"); resets++; }
            if ((p[33] & (SYN | RST)) != 0) return;
            int header = 20 + (p[32] >> 4 & 15) * 4, length = size - header, seq = get32(p, 24);
            int time = get32(p, 44);
            if (length == 0) {
                // Android ignores an ACK outside its window or with an older timestamp.
                if (seq - phoneNext < 0 || seq - phoneRight > 0 || time < lastTime) return;
                uploadAcked = Math.max(uploadAcked, get32(p, 28));
                if (seq == phoneNext) lastTime = time;
                return;
            }
            if (loss > 0 && random.nextDouble() < loss) return;
            if (seq + length - phoneNext <= 0 || seq != phoneNext) { check(loss > 0, "order"); return; }
            check(time >= lastTime, "older timestamp would be rejected");
            check(seq + length - phoneRight <= 0 || unread == 0 || phoneRight - seq > 0 && length > phoneRight - seq, "beyond the real window");
            for (int i = 0; i < length; i++) check(p[header + i] == (byte) ((seq - relayStart + i) * 31 >> 3), "payload");
            uploadAcked = Math.max(uploadAcked, get32(p, 28));
            lastTime = time; phoneNext += length; unread += length; delivered += length;
            if ((p[33] & FIN) != 0) { check(delivered == total, "FIN before the last byte"); finished = true; }
        }
        void step(boolean reads) throws IOException {
            for (int burst = random.nextInt(12); burst > 0; burst--) {
                int length = Math.min(Math.min(1 + random.nextInt(MSS), relayRight - relayNext), total - (relayNext - relayStart));
                if (length <= 0) break;
                int seq = relayNext; relayNext += length; send(seq, length);
            }
            if (loss > 0 && relayNext != phoneNext && random.nextInt(4) == 0) {
                // Go back to what Android is missing, as a retransmission timeout does.
                for (int seq = phoneNext; seq != relayNext; ) { int length = Math.min(MSS, relayNext - seq); send(seq, length); seq += length; }
            }
            if (reads) unread = random.nextInt(3) == 0 ? 0 : random.nextInt(unread + 1);
            acknowledge();
        }
    }

    static Connection connect(Random random, int limit, int total, boolean scaled, double loss) throws IOException {
        Connection[] target = new Connection[1];
        ReceiveWindow[] window = {new ReceiveWindow((p, size) -> target[0].receive(p, size))};
        target[0] = new Connection(window, random, 40000, limit, total, scaled, loss);
        target[0].open();
        return target[0];
    }

    /** A window whose app has a full 51,200-byte buffer, with ten more segments held. */
    static final class Full {
        static final int RELAY = 1000000, PHONE = 5000, SEGMENT = 5120, WINDOW = 10 * SEGMENT;
        final ArrayDeque<byte[]> sent = new ArrayDeque<>();
        final ReceiveWindow window = new ReceiveWindow((p, size) -> {
            check(checksum(p, 20, size, checksum(p, 12, 20, 6 + size - 20)) == 0xffff, "downlink checksum");
            sent.add(java.util.Arrays.copyOf(p, size));
        });
        int clock = 1;
        Full() throws IOException {
            byte[] syn = packet(false, 40000, PHONE - 1, 0, SYN, 65535, 1, null, 0, true);
            window.fromPhone(syn, syn.length);
            byte[] reply = packet(true, 40000, RELAY - 1, PHONE, SYN | ACK, 65535, 1, null, 0, true);
            window.fromRelay(reply, reply.length);
            phone(PHONE, RELAY, WINDOW);
            for (int i = 0; i < 20; i++) relay(RELAY + i * SEGMENT, PHONE, SEGMENT);
            phone(PHONE, RELAY + WINDOW, 0);
            sent.clear();
        }
        void phone(int seq, int ack, int free) throws IOException {
            byte[] p = packet(false, 40000, seq, ack, ACK, free >> SCALE, clock, null, 0, false);
            window.fromPhone(p, p.length);
        }
        void relay(int seq, int ack, int length) throws IOException {
            byte[] p = packet(true, 40000, seq, ack, ACK, 1000, ++clock, new byte[length], length, false);
            window.fromRelay(p, p.length);
        }
    }

    public static void main(String[] args) throws Exception {
        for (int seed = 0; seed < 400; seed++) {
            Random random = new Random(seed);
            int limit = new int[]{4096, 20000, 55000, 110208, 4 << 20}[seed % 5];
            Connection c = connect(random, limit, 200000 + random.nextInt(800000), seed % 7 != 0, seed % 3 == 0 ? 0.02 : 0);
            for (int i = 0; !c.finished; i++) { check(i < 60000, "stalled with seed " + seed + " at " + c.delivered + "/" + c.total); c.step(true); }
        }
        // An app that stops reading must not hold up ACKs for its own upload.
        Connection paused = connect(new Random(1), 55000, 4 << 20, true, 0);
        for (int i = 0; i < 200; i++) paused.step(false);
        check(paused.relayNext - paused.phoneNext > 300000, "nothing was held for the paused app");
        paused.phoneSeq += 3000;
        byte[] ack = packet(true, 40000, paused.relayNext, paused.phoneSeq, ACK, 1000, ++paused.clock, null, 0, false);
        paused.window.fromRelay(ack, ack.length);
        check(paused.uploadAcked == paused.phoneSeq, "upload ACK waited behind held data");
        for (int i = 0; !paused.finished; i++) { check(i < 200000, "paused app did not resume"); paused.step(true); }

        // The same must hold after lost packets and retransmissions with newer timestamps.
        for (int seed = 0; seed < 50; seed++) {
            Connection c = connect(new Random(seed), 55000, 4 << 20, true, 0.02);
            for (int i = 0; i < 200; i++) c.step(false);
            c.phoneSeq += 3000;
            byte[] p = packet(true, 40000, c.relayNext, c.phoneSeq, ACK, 1000, ++c.clock, null, 0, false);
            c.window.fromRelay(p, p.length);
            check(c.uploadAcked == c.phoneSeq, "upload ACK was rejected after packet loss, seed " + seed);
        }

        // Data beyond the offered window must not be held, whatever the relay sends.
        Connection flood = connect(new Random(3), 55000, 4 << 20, true, 0);
        for (int i = 0; i < 200; i++) flood.step(false);
        int edge = flood.relayRight;
        for (int seq = flood.relayNext, i = 0; i < 100; i++, seq += 1000) flood.send(seq, 1000);
        for (int i = 0; i < 100; i++) { flood.unread = 0; flood.acknowledge(); }
        check(flood.phoneNext - edge <= 0, "held data beyond the offered window");

        // A FIN takes one sequence number beyond a window that the data filled exactly.
        Connection full = connect(new Random(4), 55000, 512 * 1024, true, 0);
        while (full.relayNext - full.relayStart < full.total) {
            int length = Math.min(MSS, full.total - (full.relayNext - full.relayStart));
            full.send(full.relayNext, length); full.relayNext += length;
        }
        for (int i = 0; i < 100 && !full.finished; i++) { full.unread = 0; full.acknowledge(); }
        check(full.finished, "FIN after a full window was lost");

        // If Android's window update was lost, a retransmission of held data must make it repeat the update.
        Full lost = new Full();
        lost.relay(Full.RELAY + Full.WINDOW, Full.PHONE, Full.SEGMENT);
        check(lost.sent.size() == 1 && lost.sent.peek().length == 52 && get32(lost.sent.peek(), 24) == Full.RELAY + Full.WINDOW - 1, "no window probe");

        // Held data must not carry an ACK far behind the upload progress Android already knows.
        Full stale = new Full();
        stale.relay(Full.RELAY + 2 * Full.WINDOW, Full.PHONE + (2 << 20), 0);
        stale.sent.clear();
        stale.phone(Full.PHONE + (2 << 20), Full.RELAY + Full.WINDOW, Full.WINDOW);
        check(stale.sent.size() == 10, "held data was not released");
        for (byte[] p : stale.sent) check(get32(p, 28) == Full.PHONE + (2 << 20), "held data kept an old ACK");

        // A retransmission of held data can also bring a new upload ACK.
        Full carried = new Full();
        carried.relay(Full.RELAY + Full.WINDOW + Full.SEGMENT, Full.PHONE + 3000, Full.SEGMENT);
        check(!carried.sent.isEmpty() && get32(carried.sent.peek(), 28) == Full.PHONE + 3000, "upload ACK on a retransmission was lost");

        // A reset must reach the app even while data is held.
        Connection reset = connect(new Random(2), 55000, 4 << 20, true, 0);
        for (int i = 0; i < 200; i++) reset.step(false);
        byte[] rst = packet(true, 40000, reset.relayNext, reset.phoneSeq, RST | ACK, 0, ++reset.clock, null, 0, false);
        reset.window.fromRelay(rst, rst.length);
        check(reset.resets == 1, "reset was not delivered");

        // IPv6 packets pass through unchanged, even if their bytes look like a tracked IPv4 connection.
        Full mixed = new Full();
        byte[] ipv6 = packet(true, 40000, Full.RELAY + 2 * Full.WINDOW, Full.PHONE, ACK, 1000, 2, new byte[100], 100, false);
        ipv6[0] = 0x65;
        byte[] original = ipv6.clone();
        mixed.window.fromPhone(ipv6, ipv6.length);
        check(java.util.Arrays.equals(ipv6, original), "IPv6 upload was changed");
        mixed.window.fromRelay(ipv6, ipv6.length);
        check(mixed.sent.size() == 1 && java.util.Arrays.equals(mixed.sent.peek(), original), "IPv6 download was held or changed");

        // Many paused apps together stay within the memory budget.
        ArrayDeque<Connection> all = new ArrayDeque<>();
        Connection[] byPort = new Connection[70000];
        ReceiveWindow[] shared = {new ReceiveWindow((p, size) -> byPort[get16(p, 22)].receive(p, size))};
        for (int port = 40000; port < 40200; port++) {
            Connection c = new Connection(shared, new Random(port), port, 55000, 1 << 20, true, 0);
            byPort[port] = c; c.open(); all.add(c);
        }
        for (int i = 0; i < 200; i++) for (Connection c : all) c.step(false);
        long held = 0;
        for (Connection c : all) held += c.relayNext - c.phoneNext;
        check(held > 8 << 20 && held <= 16 << 20, "held " + held + " bytes");
        for (Connection c : all) for (int i = 0; !c.finished; i++) { check(i < 200000, "budgeted app did not resume"); c.step(true); }
        System.out.println("PASS: receive window keeps order, limits, checksums and recovery across 400 simulated transfers");
    }
}
