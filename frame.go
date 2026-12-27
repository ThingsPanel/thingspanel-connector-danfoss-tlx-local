package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type sample struct {
	remoteID string
	observed time.Time
	values   map[string]any
}

const (
	paramPowerTotal uint16 = 0x0246
	paramPowerL1    uint16 = 0x0242
	paramPowerL2    uint16 = 0x0243
	paramPowerL3    uint16 = 0x0244
	paramEnergy     uint16 = 0x0102
	paramVoltageL1  uint16 = 0x023c
	paramVoltageL2  uint16 = 0x023d
	paramVoltageL3  uint16 = 0x023e
	paramCurrentL1  uint16 = 0x023f
	paramCurrentL2  uint16 = 0x0240
	paramCurrentL3  uint16 = 0x0241
)

var source = [2]byte{0, 2}
var nodePattern = regexp.MustCompile(`^[0-9a-fA-F]-[0-9a-fA-F]-[0-9a-fA-F]{1,2}$`)

func parseNode(s string) ([2]byte, error) {
	if !nodePattern.MatchString(s) {
		return [2]byte{}, errors.New("explicit node N-S-NN required")
	}
	parts := strings.Split(s, "-")
	a, _ := strconv.ParseUint(parts[0], 16, 4)
	b, _ := strconv.ParseUint(parts[1], 16, 4)
	c, _ := strconv.ParseUint(parts[2], 16, 8)
	node := [2]byte{byte(a<<4 | b), byte(c)}
	if node == [2]byte{} || node == source || node == [2]byte{0xff, 0xff} {
		return [2]byte{}, errors.New("invalid or broadcast node")
	}
	return node, nil
}
func endpointID(c endpointConfig) string {
	h := sha256.Sum256(append([]byte(c.addr+"\x00"), c.node[:]...))
	return "tlx-" + hex.EncodeToString(h[:16])
}

// Reflected CRC-16/X25: RFC 1662 polynomial and initial/final XOR.
func crc(data []byte) uint16 {
	r := uint16(0xffff)
	for _, b := range data {
		r ^= uint16(b)
		for i := 0; i < 8; i++ {
			if r&1 == 1 {
				r = (r >> 1) ^ 0x8408
			} else {
				r >>= 1
			}
		}
	}
	return ^r
}
func encodeFrame(body []byte) []byte {
	raw := append(append([]byte{}, body...), 0, 0)
	binary.LittleEndian.PutUint16(raw[len(body):], crc(body))
	out := []byte{0x7e}
	for _, b := range raw {
		if b == 0x7e || b == 0x7d {
			out = append(out, 0x7d, b^0x20)
		} else {
			out = append(out, b)
		}
	}
	return append(out, 0x7e)
}
func readFrame(r *bufio.Reader) ([]byte, error) {
	var raw []byte
	started, escape := false, false
	for i := 0; i < 512; i++ {
		b, e := r.ReadByte()
		if e != nil {
			return nil, errors.New("ComLynx frame read failed")
		}
		if !started {
			if b == 0x7e {
				started = true
			}
			continue
		}
		if b == 0x7e && !escape {
			if len(raw) == 0 {
				continue
			}
			if len(raw) < 10 {
				return nil, errors.New("short frame")
			}
			body := raw[:len(raw)-2]
			if crc(body) != binary.LittleEndian.Uint16(raw[len(raw)-2:]) {
				return nil, errors.New("CRC mismatch")
			}
			return body, nil
		}
		if escape {
			if b != 0x5e && b != 0x5d {
				return nil, errors.New("invalid frame escaping")
			}
			raw = append(raw, b^0x20)
			escape = false
		} else if b == 0x7d {
			escape = true
		} else {
			raw = append(raw, b)
		}
		if len(raw) > 128 {
			return nil, errors.New("oversized frame")
		}
	}
	return nil, errors.New("frame limit reached")
}
func readRequest(node [2]byte, param uint16) ([]byte, error) {
	switch param {
	case paramPowerTotal, paramPowerL1, paramPowerL2, paramPowerL3, paramEnergy, paramVoltageL1, paramVoltageL2, paramVoltageL3, paramCurrentL1, paramCurrentL2, paramCurrentL3:
	default:
		return nil, errors.New("parameter outside read allowlist")
	}
	if node == [2]byte{} || node == source || node == [2]byte{0xff, 0xff} {
		return nil, errors.New("invalid node")
	}
	return encodeFrame([]byte{0xff, 3, source[0], source[1], node[0], node[1], 10, 1, 0xc8, 8, 0xd0, byte(param >> 8), byte(param), 0x80, 0, 0, 0, 0}), nil
}
func parseReply(body []byte, node [2]byte, param uint16) (uint32, error) {
	if len(body) != 18 || body[0] != 0xff || body[1] != 3 || body[2] != node[0] || body[3] != node[1] || body[4] != source[0] || body[5] != source[1] || body[6] != 10 || body[7] != 0x81 || body[8] != 0xc8 || body[10] != 0x80 || body[11] != byte(param>>8) || body[12] != byte(param) {
		return 0, errors.New("unexpected ComLynx source, destination, type or parameter")
	}
	return binary.LittleEndian.Uint32(body[14:18]), nil
}
