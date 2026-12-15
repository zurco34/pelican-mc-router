// Package monitoring performs bounded, read-only control-plane diagnostics.
package monitoring

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"unicode"
)

const maxPacket = 131072

var errProtocol = errors.New("invalid Minecraft status response")

func writeVarInt(w io.ByteWriter, n uint32) {
	for n >= 128 {
		_ = w.WriteByte(byte(n) | 128)
		n >>= 7
	}
	_ = w.WriteByte(byte(n))
}
func readVarInt(r io.ByteReader) (int, error) {
	var n uint32
	for i := 0; i < 5; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		if i == 4 && b > 15 {
			return 0, errProtocol
		}
		n |= uint32(b&127) << uint(7*i)
		if b&128 == 0 {
			if n > maxPacket {
				return 0, errProtocol
			}
			return int(n), nil
		}
	}
	return 0, errProtocol
}
func packet(payload []byte) []byte {
	var b bytes.Buffer
	writeVarInt(&b, uint32(len(payload)))
	b.Write(payload)
	return b.Bytes()
}

type javaStatus struct {
	Version struct {
		Name string `json:"name"`
	} `json:"version"`
	Players struct {
		Online *int `json:"online"`
		Max    *int `json:"max"`
	} `json:"players"`
}

// status uses modern Java Server List Ping. No MOTD, icon or player identities
// are retained. Packet and string allocations are bounded before decoding.
func status(conn net.Conn, host string, port int) (javaStatus, error) {
	var handshake bytes.Buffer
	handshake.WriteByte(0)
	writeVarInt(&handshake, ^uint32(0))
	writeVarInt(&handshake, uint32(len(host)))
	handshake.WriteString(host)
	_ = binary.Write(&handshake, binary.BigEndian, uint16(port))
	handshake.WriteByte(1)
	if _, err := io.Copy(conn, bytes.NewReader(append(packet(handshake.Bytes()), 1, 0))); err != nil {
		return javaStatus{}, err
	}
	reader := bufio.NewReader(conn)
	size, err := readVarInt(reader)
	if err != nil || size < 3 {
		return javaStatus{}, errProtocol
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(reader, raw); err != nil {
		return javaStatus{}, err
	}
	data := bytes.NewReader(raw)
	id, err := readVarInt(data)
	if err != nil || id != 0 {
		return javaStatus{}, errProtocol
	}
	length, err := readVarInt(data)
	if err != nil || length != data.Len() || length > maxPacket-8 {
		return javaStatus{}, errProtocol
	}
	var result javaStatus
	if err := json.Unmarshal(raw[len(raw)-length:], &result); err != nil {
		return result, errProtocol
	}
	if result.Version.Name == "" || result.Players.Online == nil || result.Players.Max == nil || *result.Players.Online < 0 || *result.Players.Max < 0 {
		return result, errProtocol
	}
	result.Version.Name = safeText(result.Version.Name, 96)
	if result.Version.Name == "" {
		return result, errProtocol
	}
	return result, nil
}
func safeText(s string, limit int) string {
	out := []rune{}
	for _, r := range s {
		if !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) {
			out = append(out, r)
		}
		if len(out) >= limit {
			break
		}
	}
	return string(out)
}
