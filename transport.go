package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type endpointConfig struct {
	host, addr, mode  string
	node              [2]byte
	port              int
	energy, phases    bool
	timeout, interval time.Duration
}

func numeric(m map[string]any, k string, def, min, max int) (int, error) {
	raw, ok := m[k]
	if !ok || raw == nil || raw == "" {
		return def, nil
	}
	var n int
	switch x := raw.(type) {
	case float64:
		n = int(x)
		if float64(n) != x {
			return 0, fmt.Errorf("%s must be integer", k)
		}
	case int:
		n = x
	case string:
		var err error
		n, err = strconv.Atoi(x)
		if err != nil {
			return 0, fmt.Errorf("%s must be integer", k)
		}
	default:
		return 0, fmt.Errorf("%s must be integer", k)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("%s outside range", k)
	}
	return n, nil
}
func parseConfig(v map[string]any) (endpointConfig, error) {
	c := endpointConfig{host: strings.ToLower(strings.Trim(value(v, "host"), "[]")), mode: value(v, "power_mode"), energy: true}
	if c.host == "" || strings.ContainsAny(c.host, "/\\@?#% \r\n\t") || (strings.Contains(c.host, ":") && net.ParseIP(c.host) == nil) {
		return c, errors.New("host must be hostname or IP")
	}
	if c.mode == "" {
		c.mode = "aggregate"
	}
	if c.mode != "aggregate" && c.mode != "phase_sum" {
		return c, errors.New("invalid power mode")
	}
	var e error
	c.node, e = parseNode(value(v, "node"))
	if e != nil {
		return c, e
	}
	for _, f := range []struct {
		key string
		ptr *bool
	}{{"include_energy", &c.energy}, {"include_phase_values", &c.phases}} {
		if x, ok := v[f.key]; ok {
			b, ok := x.(bool)
			if !ok {
				return c, errors.New("boolean option required")
			}
			*f.ptr = b
		}
	}
	c.port, e = numeric(v, "port", 4196, 1, 65535)
	if e != nil {
		return c, e
	}
	t, e := numeric(v, "timeout_seconds", 15, 1, 60)
	if e != nil {
		return c, e
	}
	i, e := numeric(v, "interval_seconds", 30, 1, 3600)
	if e != nil {
		return c, e
	}
	c.timeout = time.Duration(t) * time.Second
	c.interval = time.Duration(i) * time.Second
	c.addr = net.JoinHostPort(c.host, strconv.Itoa(c.port))
	return c, nil
}
func parseCIDRs(raw string, managed bool) ([]*net.IPNet, error) {
	if strings.TrimSpace(raw) == "" {
		if managed {
			return nil, errors.New("DANFOSS_ALLOWED_CIDRS required in managed mode")
		}
		raw = "127.0.0.0/8,::1/128"
	}
	var out []*net.IPNet
	for _, item := range strings.Split(raw, ",") {
		_, n, e := net.ParseCIDR(strings.TrimSpace(item))
		if e != nil {
			return nil, errors.New("invalid DANFOSS_ALLOWED_CIDRS")
		}
		ones, _ := n.Mask.Size()
		if ones == 0 {
			return nil, errors.New("allowlist /0 forbidden")
		}
		out = append(out, n)
	}
	return out, nil
}
func permitted(ip net.IP, allow []*net.IPNet) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range allow {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
func dialAllowed(ctx context.Context, network, address string, allow []*net.IPNet) (net.Conn, error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil {
		return nil, errors.New("invalid upstream address")
	}
	ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
	if e != nil || len(ips) == 0 {
		return nil, errors.New("upstream DNS failed")
	}
	// Reject mixed DNS response rather than choosing a possibly unsafe endpoint.
	for _, ip := range ips {
		if !permitted(ip.IP, allow) {
			return nil, errors.New("upstream address outside operator allowlist")
		}
	}
	d := net.Dialer{}
	var last error
	for _, ip := range ips {
		conn, e := d.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if e == nil {
			return conn, nil
		}
		last = e
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	_ = last
	return nil, errors.New("upstream connection failed")
}

// A ComLynx bus is single-master. Serialize every actual acquisition in this
// instance, including discovery and independently bound node workers.
var busGate = make(chan struct{}, 1)

func collect(ctx context.Context, c endpointConfig, allow []*net.IPNet) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	select {
	case busGate <- struct{}{}:
		defer func() { <-busGate }()
	case <-ctx.Done():
		return sample{}, ctx.Err()
	}
	conn, e := dialAllowed(ctx, "tcp", c.addr, allow)
	if e != nil {
		return sample{}, e
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	reader := bufio.NewReaderSize(conn, 256)
	read := func(param uint16) (uint32, error) {
		request, e := readRequest(c.node, param)
		if e != nil {
			return 0, e
		}
		n, e := conn.Write(request)
		if e != nil || n != len(request) {
			return 0, errors.New("ComLynx read dispatch failed")
		}
		body, e := readFrame(reader)
		if e != nil {
			return 0, e
		}
		return parseReply(body, c.node, param)
	}
	out := map[string]any{}
	if c.mode == "aggregate" {
		v, e := read(paramPowerTotal)
		if e != nil {
			return sample{}, e
		}
		out["power_w"] = float64(int32(v))
	}
	if c.mode == "phase_sum" || c.phases {
		var sum float64
		for i, id := range []uint16{paramPowerL1, paramPowerL2, paramPowerL3} {
			v, e := read(id)
			if e != nil {
				return sample{}, e
			}
			f := float64(int32(v))
			sum += f
			out[fmt.Sprintf("power_l%d_w", i+1)] = f
		}
		if c.mode == "phase_sum" {
			out["power_w"] = sum
		}
	}
	if c.energy {
		v, e := read(paramEnergy)
		if e != nil {
			return sample{}, e
		}
		out["energy_kwh"] = float64(v) / 1000
	}
	if c.phases {
		for i, id := range []uint16{paramVoltageL1, paramVoltageL2, paramVoltageL3} {
			v, e := read(id)
			if e != nil {
				return sample{}, e
			}
			out[fmt.Sprintf("voltage_l%d_v", i+1)] = float64(v) / 10
		}
		for i, id := range []uint16{paramCurrentL1, paramCurrentL2, paramCurrentL3} {
			v, e := read(id)
			if e != nil {
				return sample{}, e
			}
			out[fmt.Sprintf("current_l%d_a", i+1)] = float64(v) / 1000
		}
	}
	return sample{remoteID: endpointID(c), observed: time.Now().UTC(), values: out}, nil
}
