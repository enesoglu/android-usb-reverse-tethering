package relay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// syntheticFrame returns a deterministic, structurally valid IPv4 frame of size
// bytes. The addresses come from documentation ranges and the payload repeats a
// byte pattern, so no frame carries real traffic.
func syntheticFrame(size int) []byte {
	packet := make([]byte, size)
	packet[0] = 0x45 // IPv4, 20-byte header
	binary.BigEndian.PutUint16(packet[2:4], uint16(size))
	packet[8] = 64   // TTL
	packet[9] = 0x11 // UDP
	copy(packet[12:16], []byte{203, 0, 113, 9})
	copy(packet[16:20], []byte{198, 51, 100, 7})
	for index := 20; index < size; index++ {
		packet[index] = byte(size + index*31)
	}
	return packet
}

func TestPacketFramingRoundTripsSyntheticSizes(t *testing.T) {
	for _, size := range []int{20, 21, 28, 60, 576, 1480, 1500, 9000} {
		packet := syntheticFrame(size)
		var wire bytes.Buffer
		if err := WritePacket(&wire, packet); err != nil {
			t.Fatalf("%d-byte frame: %v", size, err)
		}
		if wire.Len() != size+2 || int(binary.BigEndian.Uint16(wire.Bytes()[:2])) != size {
			t.Fatalf("%d-byte frame carries an unexpected prefix", size)
		}
		decoded, err := ReadPacket(bytes.NewReader(wire.Bytes()))
		if err != nil || !bytes.Equal(decoded, packet) {
			t.Fatalf("%d-byte frame changed in transit: %v", size, err)
		}
	}
}

func TestPacketFramingRejectsOutOfRangeSizes(t *testing.T) {
	for _, size := range []int{0, 1, 19, MTU + 1} {
		if err := WritePacket(&bytes.Buffer{}, make([]byte, size)); err == nil {
			t.Errorf("encoder accepted %d bytes", size)
		}
	}
	// A prefix can declare a frame below the smallest IPv4 header or above the
	// session limit; the decoder must reject it before reading a payload.
	for _, size := range []int{1, 19, MTU + 1, 65535} {
		var prefix [2]byte
		binary.BigEndian.PutUint16(prefix[:], uint16(size))
		if _, err := ReadPacket(bytes.NewReader(prefix[:])); err == nil || err.Error() != "invalid packet size" {
			t.Errorf("decoder rejected declared size %d with %v, want invalid packet size", size, err)
		}
	}
	if _, err := ReadPacket(bytes.NewReader([]byte{0, 0, 1})); !errors.Is(err, ErrPeerDisconnected) {
		t.Errorf("disconnect control frame returned %v, want peer disconnected", err)
	}
}

// FuzzPacketFraming exercises the in-memory encoder and decoder pair. Every
// generated frame is built locally: the target never opens a socket.
func FuzzPacketFraming(f *testing.F) {
	for _, size := range []int{20, 21, 40, 576, 1500, 9000} {
		f.Add(uint16(size-20), uint8(0))
		f.Add(uint16(size-20), uint8(1))
	}
	f.Fuzz(func(t *testing.T, length uint16, variant uint8) {
		size := 20 + int(length)%(MTU-19)
		packet := syntheticFrame(size)
		var first, second bytes.Buffer
		if err := WritePacket(&first, packet); err != nil {
			t.Fatalf("encode %d bytes: %v", size, err)
		}
		if err := WritePacket(&second, packet); err != nil {
			t.Fatalf("re-encode %d bytes: %v", size, err)
		}
		if !bytes.Equal(first.Bytes(), second.Bytes()) {
			t.Fatalf("encoding %d bytes is not deterministic", size)
		}
		wire := first.Bytes()
		if variant&1 == 0 {
			decoded, err := ReadPacket(bytes.NewReader(wire))
			if err != nil || !bytes.Equal(decoded, packet) {
				t.Fatalf("round trip changed %d bytes: %v", size, err)
			}
			return
		}
		// The serve loop reuses one scratch buffer across frames.
		scratch := make([]byte, size)
		decoded, err := readPacketInto(bytes.NewReader(wire), scratch, MTU)
		if err != nil || !bytes.Equal(decoded, packet) {
			t.Fatalf("scratch round trip changed %d bytes: %v", size, err)
		}
		if &decoded[0] != &scratch[0] {
			t.Fatalf("scratch buffer was not reused for %d bytes", size)
		}
		// A frame whose declared length disagrees with its payload is rejected
		// with a typed error that never echoes addresses or payload.
		corrupt := append([]byte(nil), wire...)
		binary.BigEndian.PutUint16(corrupt[4:6], uint16(size+1))
		_, err = ReadPacket(bytes.NewReader(corrupt))
		var invalid *InvalidPacketError
		if !errors.As(err, &invalid) {
			t.Fatalf("inconsistent declared length for %d bytes returned %v", size, err)
		}
		if invalid.Version != 4 || invalid.HeaderLength != 20 || invalid.DeclaredLength != size+1 || invalid.ReceivedLength != size {
			t.Fatalf("unexpected diagnostic for %d bytes: %+v", size, invalid)
		}
		if invalid.Error() != "invalid ipv4 packet" {
			t.Fatalf("diagnostic leaked frame contents: %q", invalid.Error())
		}
	})
}
