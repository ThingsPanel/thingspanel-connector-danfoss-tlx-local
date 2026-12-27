package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var fixtureNode = [2]byte{0xc6, 0xb1}

func allowLoop(t *testing.T) []*net.IPNet {
	t.Helper()
	n, e := parseCIDRs("127.0.0.0/8", true)
	if e != nil {
		t.Fatal(e)
	}
	return n
}
func credentials(host string, port int, mode string) map[string]any {
	return map[string]any{"host": host, "port": port, "node": "c-6-b1", "power_mode": mode, "include_energy": true, "include_phase_values": true, "interval_seconds": 1, "timeout_seconds": 2}
}
func fixtureReply(node [2]byte, id uint16, v uint32) []byte {
	body := []byte{0xff, 3, node[0], node[1], source[0], source[1], 10, 0x81, 0xc8, 0x0d, 0x80, byte(id >> 8), byte(id), 7, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(body[14:], v)
	return encodeFrame(body)
}
func gateway(t *testing.T, fail *atomic.Bool) (string, int, func()) {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(4 * time.Second))
				if fail != nil && fail.Load() {
					return
				}
				r := bufio.NewReader(c)
				for {
					body, e := readFrame(r)
					if e != nil {
						return
					}
					if len(body) != 18 || body[2] != 0 || body[3] != 2 || body[4] != fixtureNode[0] || body[5] != fixtureNode[1] || body[7] != 1 || body[8] != 0xc8 || body[9] != 8 || body[10] != 0xd0 || body[13] != 0x80 || body[14] != 0 || body[15] != 0 || body[16] != 0 || body[17] != 0 {
						return
					}
					id := binary.BigEndian.Uint16(body[11:13])
					vals := map[uint16]uint32{paramPowerTotal: 900, paramPowerL1: 250, paramPowerL2: 350, paramPowerL3: 300, paramEnergy: 123456, paramVoltageL1: 2300, paramVoltageL2: 2310, paramVoltageL3: 2295, paramCurrentL1: 1250, paramCurrentL2: 1500, paramCurrentL3: 0}
					val, ok := vals[id]
					if !ok {
						return
					}
					reply := fixtureReply(fixtureNode, id, val)
					_, _ = c.Write(reply[:6])
					_, _ = c.Write(reply[6:])
				}
			}()
		}
	}()
	return "127.0.0.1", l.Addr().(*net.TCPAddr).Port, func() { l.Close() }
}
func TestProtocol(t *testing.T) {
	if crc([]byte("123456789")) != 0x906e {
		t.Fatal("CRC known vector")
	}
	for _, s := range []string{"", "f-f-ff", "0-0-02", "0-0-0", "10-0-00", "c-6-b1junk"} {
		if _, e := parseNode(s); e == nil {
			t.Fatal("invalid node")
		}
	}
	reply := fixtureReply(fixtureNode, paramPowerTotal, 0x7e7d)
	body, e := readFrame(bufio.NewReader(strings.NewReader(string(reply))))
	if e != nil {
		t.Fatal(e)
	}
	v, e := parseReply(body, fixtureNode, paramPowerTotal)
	if e != nil || v != 0x7e7d {
		t.Fatal("escaped frame")
	}
	if _, e := parseReply(body, [2]byte{0xc6, 0xb2}, paramPowerTotal); e == nil {
		t.Fatal("wrong source")
	}
	if _, e := parseReply(body, fixtureNode, paramEnergy); e == nil {
		t.Fatal("wrong param")
	}
	body[5] = 3
	if _, e := parseReply(body, fixtureNode, paramPowerTotal); e == nil {
		t.Fatal("wrong destination")
	}
	reply[3] ^= 1
	if _, e := readFrame(bufio.NewReader(strings.NewReader(string(reply)))); e == nil {
		t.Fatal("CRC failure accepted")
	}
	if _, e := readRequest(fixtureNode, 0xffff); e == nil {
		t.Fatal("arbitrary param accepted")
	}
}
func TestActualTCP(t *testing.T) {
	host, p, close := gateway(t, nil)
	defer close()
	for _, mode := range []string{"aggregate", "phase_sum"} {
		c, e := parseConfig(credentials(host, p, mode))
		if e != nil {
			t.Fatal(e)
		}
		s, e := collect(context.Background(), c, allowLoop(t))
		if e != nil || s.remoteID != endpointID(c) {
			t.Fatal("sample", e)
		}
		for k, v := range map[string]float64{"power_w": 900, "energy_kwh": 123.456, "power_l1_w": 250, "power_l2_w": 350, "power_l3_w": 300, "current_l1_a": 1.25, "current_l3_a": 0, "voltage_l3_v": 229.5} {
			if s.values[k] != v {
				t.Fatalf("%s=%v want %v", k, s.values[k], v)
			}
		}
		if _, e := collect(context.Background(), c, nil); e == nil {
			t.Fatal("unauthorized address")
		}
	}
}
func TestSDKDiscovery(t *testing.T) {
	host, p, close := gateway(t, nil)
	defer close()
	h := newHandler(sdk.ConnectorInfo{}, allowLoop(t))
	defer h.clearBindings()
	voucher := marshal(credentials(host, p, "aggregate"))
	d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: voucher, Page: 1})
	if e != nil || len(d.List) != 1 {
		t.Fatal(e)
	}
	device := d.List[0]
	pc := parseMap(device.ProtocolConfig)
	if value(pc, "remote_id") != device.DeviceNumber || value(pc, "device_number") != device.DeviceNumber {
		t.Fatal("discovery identity error")
	}
	s := httptest.NewServer(sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "danfoss-tlx-local", InstanceID: "test"}, h))
	defer s.Close()
	for path, needle := range map[string]string{"/health": "ok", "/api/v1/form/config": "node", "/api/v1/plugin/device/list?voucher=" + url.QueryEscape(voucher) + "&page=1": device.DeviceNumber} {
		resp, e := http.Get(s.URL + path)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(b), needle) {
			t.Fatal("SDK response")
		}
	}
	cmd, e := http.Post(s.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"test","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer cmd.Body.Close()
	if cmd.StatusCode < 300 {
		t.Fatal("control accepted")
	}
}
func TestMockLifecycle(t *testing.T) {
	var fail atomic.Bool
	host, p, close := gateway(t, &fail)
	defer close()
	cfg := credentials(host, p, "phase_sum")
	c, _ := parseConfig(cfg)
	remote := endpointID(c)
	var present atomic.Bool
	present.Store(true)
	var token atomic.Value
	token.Store("token1")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime" || r.URL.Path != "/api/v1/plugin/service/access/list" {
			w.WriteHeader(403)
			return
		}
		var devs []map[string]any
		if present.Load() {
			devs = append(devs, map[string]any{"id": "platform-a", "device_number": "svc-namespaced", "voucher": map[string]any{"username": token.Load()}, "protocol_config": map[string]any{"remote_id": remote, "device_number": remote, "host": "169.254.169.254"}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"voucher": cfg, "devices": devs}}})
	}))
	defer mock.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "danfoss-tlx-local", RuntimeToken: "runtime", BackendURL: mock.URL}
	h := newHandler(info, allowLoop(t))
	defer h.clearBindings()
	events := make(chan string, 30)
	h.sink = func(id, key string, s *sample) error {
		if id != "platform-a" {
			return fmt.Errorf("wrong id")
		}
		events <- fmt.Sprintf("%s:%t", key, s != nil)
		return nil
	}
	client := sdk.NewPlatformClient(info, nil)
	apply := func() {
		t.Helper()
		if e := reconcileOnce(context.Background(), client, h); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(want string) {
		t.Helper()
		deadline := time.After(9 * time.Second)
		for {
			select {
			case got := <-events:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatal("missing", want)
			}
		}
	}
	apply()
	wait("token1:true")
	b, _ := h.snapshot()
	if value(b["platform-a"], "device_number") != remote {
		t.Fatal("external number lost")
	}
	fail.Store(true)
	wait("token1:false")
	fail.Store(false)
	wait("token1:true")
	token.Store("token2")
	apply()
	wait("token2:true")
	present.Store(false)
	apply()
	b, _ = h.snapshot()
	if len(b) != 0 {
		t.Fatal("unbind failed")
	}
}
