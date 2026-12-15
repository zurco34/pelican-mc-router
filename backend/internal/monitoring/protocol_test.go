package monitoring

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestMalformedStatusFrames(t *testing.T) {
	for _, raw := range [][]byte{{0}, {2, 1, 0}, {255, 255, 255, 255, 255}, {128, 128, 128, 128, 16}, {4, 0, 10, 'x', 'x'}, packet([]byte{0, 1, '{'}), packet(append([]byte{0, 2}, '1', '2'))} {
		t.Run(string(raw), func(t *testing.T) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				buf := make([]byte, 1024)
				_, _ = server.Read(buf)
				_, _ = server.Write(raw)
			}()
			_ = client.SetDeadline(time.Now().Add(100 * time.Millisecond))
			defer client.Close()
			if _, err := status(client, "mc.example.test", 25565); err == nil {
				t.Fatal("invalid status accepted")
			}
		})
	}
}
func TestVarintBounds(t *testing.T) {
	for _, n := range []uint32{0, 1, 127, 128, 32767, maxPacket} {
		var b bytes.Buffer
		writeVarInt(&b, n)
		got, err := readVarInt(&b)
		if err != nil || got != int(n) {
			t.Fatal("varint roundtrip")
		}
	}
	if _, err := readVarInt(bytes.NewReader([]byte{128})); err != io.EOF {
		t.Fatal("truncated varint accepted")
	}
	if safeText("Paper\x00\n\u202eXYZ", 8) != "PaperXYZ" {
		t.Fatal("version sanitization failed")
	}
}
