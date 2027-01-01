package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/transport/internet"
)

// A private, device-specific transport profile. Never accept an arbitrary
// Xray configuration or a dial target from the service sync response.
type transportProfile struct {
	Fallbacks                                     []string
	Device, Service, Selection, UUID, Certificate string
	Address, ServerName, ForwardUUID              string
	Ingress, Socks                                int
}

var uuidPattern = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func (f transportProfile) port() int {
	_, port, _ := strings.Cut(f.Selection, ":")
	_, port, _ = strings.Cut(port, ":")
	n, _ := strconv.Atoi(port)
	return n
}

func (f transportProfile) validate(id string) error {
	if f.Device != id || !validID.MatchString(id) || f.Ingress < 1 || f.Ingress > 65535 || f.Certificate == "" {
		return invalid
	}
	if f.Address != "" && (net.ParseIP(f.Address) == nil || f.ServerName == "") {
		return invalid
	}
	if f.UUID != "" {
		if !uuidPattern.MatchString(f.UUID) || !validID.MatchString(f.Service) || !validSelection.MatchString(f.Selection) || f.port() > 65535 || f.port() == f.Ingress {
			return invalid
		}
	} else if f.Selection != "" || f.Service != "" || f.ForwardUUID == "" {
		return invalid
	}
	if f.ForwardUUID != "" {
		if f.ForwardUUID == f.UUID || !uuidPattern.MatchString(f.ForwardUUID) || f.Socks < 1 || f.Socks > 65535 || f.Socks == f.port() || f.Socks == f.Ingress {
			return invalid
		}
	} else if f.Socks != 0 {
		return invalid
	}
	return nil
}

// The Xray dialer is process-global. Install once before starting the only
// core. An authorization change closes reverse mux AND active local streams,
// while the independent SOCKS inbound retains its connections.
type controlledDialer struct {
	internet.DefaultSystemDialer
	portal, local string
	backups       []xnet.Destination
	forward       connectionSet
	connectionSet
}
type connectionSet struct {
	mu         sync.Mutex
	active     map[*tracked]struct{}
	generation uint64
}
type tracked struct {
	net.Conn
	gate *connectionSet
}

func (c *tracked) Close() error {
	c.gate.mu.Lock()
	delete(c.gate.active, c)
	c.gate.mu.Unlock()
	return c.Conn.Close()
}

func (d *connectionSet) enable(on bool) {
	d.mu.Lock()
	if on == (d.active != nil) {
		d.mu.Unlock()
		return
	}
	old := d.active
	d.active = nil
	d.generation++
	if on {
		d.active = make(map[*tracked]struct{})
	}
	d.mu.Unlock()
	for c := range old {
		_ = c.Conn.Close()
	}
}

func (d *controlledDialer) Dial(ctx context.Context, src xnet.Address, dst xnet.Destination, opts *internet.SocketConfig) (net.Conn, error) {
	if dst.Network != xnet.Network_TCP {
		return nil, invalid
	}
	gate := &d.connectionSet
	if in := session.InboundFromContext(ctx); in != nil && in.Tag == "forward-in" {
		if dst.NetAddr() != d.portal {
			return nil, invalid
		}
		gate = &d.forward
	} else if dst.NetAddr() != d.portal && dst.NetAddr() != d.local {
		return nil, invalid
	}
	return gate.open(func() (net.Conn, error) {
		if dst.NetAddr() != d.portal || len(d.backups) == 0 {
			return d.DefaultSystemDialer.Dial(ctx, src, dst, opts)
		}
		// Fail over before TLS. Never substitute another certificate or identity.
		var last error
		for i, candidate := range append([]xnet.Destination{dst}, d.backups...) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
			conn, err := d.DefaultSystemDialer.Dial(attempt, src, candidate, opts)
			cancel()
			if err == nil {
				if i > 0 {
					fmt.Fprintf(os.Stderr, "Connected via backup %d\n", i)
				}
				return conn, nil
			}
			last = err
		}
		return nil, last
	})
}

func (d *connectionSet) open(dial func() (net.Conn, error)) (net.Conn, error) {
	d.mu.Lock()
	enabled, gen := d.active != nil, d.generation
	d.mu.Unlock()
	if !enabled {
		return nil, invalid
	}
	conn, err := dial()
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active == nil || d.generation != gen {
		conn.Close()
		return nil, invalid
	}
	c := &tracked{Conn: conn, gate: d}
	d.active[c] = struct{}{}
	return c, nil
}

type bridge struct {
	profile  transportProfile
	gate     *controlledDialer
	instance *core.Instance
	cancel   context.CancelFunc
}

func (b *bridge) stop() {
	if b.gate != nil {
		b.gate.enable(false)
		b.gate.forward.enable(false)
	}
	if b.cancel != nil {
		b.cancel()
	}
	if b.instance != nil {
		_ = b.instance.Close()
	}
}

func (b *bridge) start(ctx context.Context, path, id string, lab bool) error {
	if err := private(path, false); err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 8192 {
		return invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	f := &b.profile
	if dec.Decode(f) != nil || dec.Decode(new(any)) != io.EOF || f.validate(id) != nil {
		return invalid
	}
	if lab {
		if f.Address != "" || f.ServerName != "" {
			return invalid
		}
		f.Address = "127.0.0.1"
		f.ServerName = "bridge.bigping.invalid"
	} else if f.Address == "" {
		return invalid
	}
	config, err := f.config()
	if err != nil {
		return invalid
	}
	conf, err := core.LoadConfig("json", bytes.NewReader(config))
	if err != nil {
		return invalid
	}
	b.gate = &controlledDialer{portal: net.JoinHostPort(f.Address, strconv.Itoa(f.Ingress)), local: net.JoinHostPort("127.0.0.1", strconv.Itoa(f.port()))}
	if len(f.Fallbacks) > 3 {
		return invalid
	}
	seen := map[string]bool{b.gate.portal: true, b.gate.local: true}
	for _, address := range f.Fallbacks {
		host, rawPort, err := net.SplitHostPort(address)
		port, parseErr := strconv.ParseUint(rawPort, 10, 16)
		ip := net.ParseIP(host)
		if err != nil || parseErr != nil || ip == nil || ip.IsUnspecified() || ip.IsMulticast() || port == 0 || (lab && !ip.IsLoopback()) || (ip.IsLoopback() && int(port) == f.Socks) {
			return invalid
		}
		candidate := xnet.TCPDestination(xnet.IPAddress(ip), xnet.Port(port))
		if seen[candidate.NetAddr()] {
			return invalid
		}
		seen[candidate.NetAddr()] = true
		b.gate.backups = append(b.gate.backups, candidate)
	}
	internet.UseAlternativeSystemDialer(b.gate)
	ctx, b.cancel = context.WithCancel(ctx)
	b.instance, err = core.NewWithContext(ctx, conf)
	if err != nil || b.instance.Start() != nil {
		return invalid
	}
	return nil
}

func (b *bridge) reconcile(allowed []service, live bool) {
	if b.gate == nil {
		return
	}
	b.gate.forward.enable(live && b.profile.ForwardUUID != "")
	if !live {
		b.gate.enable(false)
		return
	}
	for _, s := range allowed {
		if b.profile.Service == s.ID && b.profile.Selection == s.selection() {
			b.gate.enable(true)
			return
		}
	}
	b.gate.enable(false)
}

func (f transportProfile) config() ([]byte, error) {
	type object = map[string]any
	tls := object{"network": "tcp", "security": "tls", "tlsSettings": object{
		"serverName": f.ServerName, "disableSystemRoot": true,
		"certificates": []object{{"certificateFile": f.Certificate, "usage": "verify"}}}}
	proxy := func(tag, id string, reverse bool) object {
		settings := object{"address": f.Address, "port": f.Ingress, "id": id, "encryption": "none"}
		if reverse {
			settings["reverse"] = object{"tag": "incoming"}
		}
		return object{"tag": tag, "protocol": "vless", "settings": settings, "streamSettings": tls}
	}
	out := []object{{"tag": "deny", "protocol": "blackhole"}}
	in, rules := []object{}, []object{}
	if f.ForwardUUID != "" {
		in = append(in, object{"tag": "forward-in", "listen": "127.0.0.1", "port": f.Socks, "protocol": "socks", "settings": object{"udp": false}})
		out = append(out, proxy("forward", f.ForwardUUID, false))
		rules = append(rules, object{"type": "field", "inboundTag": []string{"forward-in"}, "network": "tcp", "outboundTag": "forward"})
	}
	if f.UUID != "" {
		dest := strconv.Itoa(f.port())
		out = append(out, object{"tag": "local", "protocol": "freedom", "settings": object{"finalRules": []object{
			{"action": "allow", "network": "tcp", "ip": []string{"127.0.0.1/32"}, "port": dest}, {"action": "block", "delay": "0"}}}},
			proxy("bridge", f.UUID, true))
		rules = append(rules, object{"type": "field", "inboundTag": []string{"incoming"}, "network": "tcp", "ip": []string{"127.0.0.1/32"}, "port": dest, "outboundTag": "local"})
	}
	return json.Marshal(object{"log": object{"loglevel": "none", "access": "none", "error": "none"}, "inbounds": in, "outbounds": out, "routing": object{"rules": rules}})
}
