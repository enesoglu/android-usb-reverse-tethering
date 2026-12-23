import dev.usbreverse.lab.ByteRing;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.util.Random;

/** Dependency-free checks for the downlink buffer: order, backpressure, end of stream and wakeups. */
public final class ByteRingTest {
    static void require(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static byte valueAt(long position) { return (byte) (position * 31 + (position >>> 8)); }

    static final class Pattern extends InputStream {
        final long total; long position; final Random random;
        Pattern(long total, long seed) { this.total = total; random = new Random(seed); }
        @Override public int read() { throw new UnsupportedOperationException(); }
        @Override public int read(byte[] target, int offset, int length) {
            if (position == total) return -1;
            int size = (int) Math.min(total - position, 1 + random.nextInt(length));
            for (int i = 0; i < size; i++) target[offset + i] = valueAt(position++);
            return size;
        }
    }

    static void transfer(int capacity, int total, long seed) throws Exception {
        ByteRing ring = new ByteRing(capacity);
        Thread producer = new Thread(() -> {
            try { Pattern source = new Pattern(total, seed); while (ring.fill(source)) { } ring.close(null); }
            catch (IOException error) { ring.close(error); }
        });
        producer.start();
        Random random = new Random(seed + 1);
        byte[] target = new byte[9000];
        long position = 0;
        while (position < total) {
            int size = (int) Math.min(total - position, 1 + random.nextInt(target.length));
            ring.readFully(target, 0, size);
            for (int i = 0; i < size; i++) require(target[i] == valueAt(position++), "corrupted byte");
        }
        try { ring.readFully(target, 0, 1); throw new AssertionError("missing end of stream"); }
        catch (EOFException expected) { }
        producer.join(5000);
        require(!producer.isAlive(), "producer did not finish");
    }

    static void closeWakes(boolean full) throws Exception {
        ByteRing ring = new ByteRing(8);
        InputStream source = new Pattern(64, 1);
        Thread blocked = new Thread(() -> {
            try { if (full) { while (ring.fill(source)) { } } else ring.readFully(new byte[1], 0, 1); }
            catch (IOException expected) { }
        });
        blocked.start();
        Thread.sleep(50);
        require(blocked.isAlive(), "thread should wait");
        ring.close(null);
        blocked.join(5000);
        require(!blocked.isAlive(), "close did not wake the waiting thread");
    }

    public static void main(String[] args) throws Exception {
        Thread watchdog = new Thread(() -> {
            try { Thread.sleep(30000); } catch (InterruptedException ignored) { return; }
            System.err.println("ByteRing test timed out");
            Runtime.getRuntime().halt(1);
        });
        watchdog.setDaemon(true);
        watchdog.start();
        int cases = 0;
        for (int capacity : new int[]{1, 7, 64, 9001, 524288}) {
            for (long seed = 0; seed < 5; seed++) { transfer(capacity, capacity < 64 ? 50000 : 4000000, seed); cases++; }
        }
        closeWakes(true);
        closeWakes(false);
        ByteRing failed = new ByteRing(8);
        failed.fill(new Pattern(3, 4));
        IOException cause = new IOException("cause");
        failed.close(cause);
        failed.close(null);
        byte[] one = new byte[1];
        try { while (true) failed.readFully(one, 0, 1); }
        catch (IOException error) { require(error == cause, "first failure must win"); }
        System.out.println("ByteRing: " + cases + " transfers and close checks passed");
    }
}
