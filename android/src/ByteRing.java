package dev.usbreverse.lab;

import java.io.IOException;
import java.io.InputStream;
import java.util.concurrent.locks.Condition;
import java.util.concurrent.locks.ReentrantLock;

/**
 * Bounded byte queue between the TLS reader and the TUN writer.
 * It supports exactly one producer thread and one consumer thread.
 */
public final class ByteRing {
    private final byte[] data;
    private final ReentrantLock lock = new ReentrantLock();
    private final Condition readable = lock.newCondition();
    private final Condition writable = lock.newCondition();
    private int head;
    private int count;
    private boolean readerWaiting;
    private boolean writerWaiting;
    private boolean closed;
    private IOException failure;

    public ByteRing(int capacity) {
        if (capacity < 1) throw new IllegalArgumentException("capacity must be positive");
        data = new byte[capacity];
    }

    /** Reads once from the source into free space. Returns false at end of stream or after close. */
    public boolean fill(InputStream source) throws IOException {
        int tail;
        int room;
        lock.lock();
        try {
            while (count == data.length && !closed) {
                writerWaiting = true;
                writable.awaitUninterruptibly();
            }
            if (closed) return false;
            tail = head + count;
            if (tail >= data.length) tail -= data.length;
            room = Math.min(data.length - count, data.length - tail);
        } finally { lock.unlock(); }
        // Only the producer touches free space, so the blocking read holds no lock.
        int size = source.read(data, tail, room);
        if (size < 0) return false;
        lock.lock();
        try {
            count += size;
            if (readerWaiting) { readerWaiting = false; readable.signal(); }
            return !closed;
        } finally { lock.unlock(); }
    }

    /** Copies exactly length bytes, or throws when the stream ends first. */
    public void readFully(byte[] target, int offset, int length) throws IOException {
        while (length > 0) {
            int start;
            int size;
            lock.lock();
            try {
                while (count == 0 && !closed) {
                    readerWaiting = true;
                    readable.awaitUninterruptibly();
                }
                if (count == 0) throw failure != null ? failure : new java.io.EOFException("tunnel closed");
                start = head;
                size = Math.min(length, Math.min(count, data.length - head));
            } finally { lock.unlock(); }
            System.arraycopy(data, start, target, offset, size);
            lock.lock();
            try {
                head += size;
                if (head == data.length) head = 0;
                count -= size;
                // Waking the producer for every packet would undo the batching.
                if (writerWaiting && (count <= data.length / 2)) { writerWaiting = false; writable.signal(); }
            } finally { lock.unlock(); }
            offset += size;
            length -= size;
        }
    }

    /** Ends the stream. Bytes already queued stay readable; the first failure wins. */
    public void close(IOException error) {
        lock.lock();
        try {
            if (!closed) { closed = true; failure = error; }
            readable.signalAll();
            writable.signalAll();
        } finally { lock.unlock(); }
    }
}
