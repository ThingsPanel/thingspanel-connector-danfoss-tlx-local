// Synthetic local ComLynx bridge only. Strictly rejects non-read frames.
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"time"
)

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
func encode(body []byte) []byte {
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
func read(r *bufio.Reader) ([]byte, error) {
	bad := errors.New("invalid read frame")
	var raw []byte
	started, esc := false, false
	for i := 0; i < 512; i++ {
		b, e := r.ReadByte()
		if e != nil {
			return nil, e
		}
		if !started {
			if b == 0x7e {
				started = true
			}
			continue
		}
		if b == 0x7e && !esc {
			if len(raw) == 0 {
				continue
			}
			if len(raw) != 20 {
				return nil, bad
			}
			body := raw[:18]
			if crc(body) != binary.LittleEndian.Uint16(raw[18:]) {
				return nil, bad
			}
			return body, nil
		}
		if esc {
			if b != 0x5e && b != 0x5d {
				return nil, bad
			}
			raw = append(raw, b^0x20)
			esc = false
		} else if b == 0x7d {
			esc = true
		} else {
			raw = append(raw, b)
		}
		if len(raw) > 128 {
			return nil, bad
		}
	}
	return nil, bad
}
func serve(c net.Conn, path string) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	r := bufio.NewReader(c)
	for {
		b, e := read(r)
		if e != nil {
			return
		}
		if b[0] != 0xff || b[1] != 3 || b[2] != 0 || b[3] != 2 || b[4] != 0xc6 || (b[5] != 0xb1 && b[5] != 0xb2) || b[6] != 10 || b[7] != 1 || b[8] != 0xc8 || b[9] != 8 || b[10] != 0xd0 || b[13] != 0x80 || b[14] != 0 || b[15] != 0 || b[16] != 0 || b[17] != 0 {
			return
		}
		raw, e := os.ReadFile(path)
		var f map[string]string
		if e != nil || json.Unmarshal(raw, &f) != nil {
			return
		}
		phase := f["phase"]
		if phase != "baseline" && phase != "recovery" {
			return
		}
		vals := map[uint16]uint32{0x0246: 900, 0x0102: 123456}
		if b[5] == 0xb2 {
			vals = map[uint16]uint32{0x0242: 100, 0x0243: 200, 0x0244: 300, 0x0102: 234567, 0x023c: 2300, 0x023d: 2310, 0x023e: 2295, 0x023f: 1000, 0x0240: 1500, 0x0241: 0}
		}
		if phase == "recovery" {
			if b[5] == 0xb1 {
				vals = map[uint16]uint32{0x0246: 0, 0x0102: 123700}
			} else {
				vals = map[uint16]uint32{0x0242: 0, 0x0243: 0, 0x0244: 0, 0x0102: 234700, 0x023c: 2300, 0x023d: 2310, 0x023e: 2295, 0x023f: 0, 0x0240: 0, 0x0241: 0}
			}
		}
		id := binary.BigEndian.Uint16(b[11:13])
		v, ok := vals[id]
		if !ok {
			return
		}
		reply := []byte{0xff, 3, b[4], b[5], 0, 2, 10, 0x81, 0xc8, 0x0d, 0x80, b[11], b[12], 7, 0, 0, 0, 0}
		binary.LittleEndian.PutUint32(reply[14:], v)
		if _, e := c.Write(encode(reply)); e != nil {
			return
		}
	}
}
func main() {
	path := os.Getenv("P008_LAB_STATE")
	if path == "" {
		log.Fatal("fixture state required")
	}
	l, e := net.Listen("tcp", ":4196")
	if e != nil {
		log.Fatal(e)
	}
	for {
		c, e := l.Accept()
		if e != nil {
			log.Fatal(e)
		}
		go serve(c, path)
	}
}
