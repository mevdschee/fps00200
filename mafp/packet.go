package mafp

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// A packet is
//
//	EF 01 | FF FF FF FF | type | length | payload | checksum
//
// where length counts the payload and the checksum, and the checksum is the
// 16-bit sum of everything from the type up to the checksum. Numbers are big
// endian. The payload of a command starts with the command byte, the payload
// of an answer with a status byte.
const (
	packetCommand = 0x01
	packetAnswer  = 0x07

	headerLen   = 9
	checksumLen = 2
	maxPacket   = 512
)

var packetPrefix = []byte{0xEF, 0x01, 0xFF, 0xFF, 0xFF, 0xFF}

func checksum(b []byte) uint16 {
	var sum uint16
	for _, c := range b {
		sum += uint16(c)
	}
	return sum
}

func encodePacket(kind byte, payload []byte) []byte {
	p := append([]byte{}, packetPrefix...)
	p = append(p, kind)
	p = binary.BigEndian.AppendUint16(p, uint16(len(payload)+checksumLen))
	p = append(p, payload...)
	return binary.BigEndian.AppendUint16(p, checksum(p[len(packetPrefix):]))
}

// packetLen returns the total length of the packet b starts with, or 0 when
// b is too short to tell.
func packetLen(b []byte) (int, error) {
	if len(b) < headerLen {
		return 0, nil
	}
	if b[0] != packetPrefix[0] || b[1] != packetPrefix[1] {
		return 0, fmt.Errorf("unexpected data from the reader: % x", b[:headerLen])
	}
	n := headerLen + int(binary.BigEndian.Uint16(b[7:]))
	if n < headerLen+1+checksumLen || n > maxPacket {
		return 0, fmt.Errorf("bad packet length %d", n)
	}
	return n, nil
}

// decodeAnswer checks a complete answer packet and splits its payload.
func decodeAnswer(b []byte) (status Status, data []byte, err error) {
	if b[6] != packetAnswer {
		return 0, nil, fmt.Errorf("unexpected packet type 0x%02x", b[6])
	}
	end := len(b) - checksumLen
	if checksum(b[len(packetPrefix):end]) != binary.BigEndian.Uint16(b[end:]) {
		return 0, nil, errors.New("bad checksum in the answer of the reader")
	}
	return Status(b[headerLen]), b[headerLen+1 : end], nil
}

// Status is the result code in an answer.
type Status byte

const (
	statusOK       Status = 0x00
	statusNoFinger Status = 0x02
	statusNoMatch  Status = 0x08
	statusNotFound Status = 0x09
)

// The sensor speaks the dialect of the common R30x/ZFM modules; the names
// are from their documentation.
var statusNames = map[Status]string{
	0x01:           "communication error",
	statusNoFinger: "no finger on the sensor",
	0x03:           "could not capture an image",
	0x06:           "image too messy",
	0x07:           "too few features in the image",
	statusNoMatch:  "no match",
	statusNotFound: "not found",
	0x0A:           "samples do not belong together",
	0x0B:           "slot out of range",
	0x18:           "flash error",
}

func (s Status) Error() string {
	if n, ok := statusNames[s]; ok {
		return fmt.Sprintf("%s (0x%02x)", n, byte(s))
	}
	return fmt.Sprintf("status 0x%02x", byte(s))
}
