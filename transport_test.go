package main

import (
	"context"
	xnet "github.com/xtls/xray-core/common/net"
	"net"
	"testing"
	"time"
)

func TestGateRevoke(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	target := xnet.TCPDestination(xnet.LocalHostIP, xnet.Port(l.Addr().(*net.TCPAddr).Port))
	dial := &controlledDialer{local: target.NetAddr()}
	open := func() (net.Conn, error) { return dial.Dial(context.Background(), nil, target, nil) }
	if _, err = open(); err == nil {
		t.Fatal("not yet approved")
	}
	dial.enable(true)
	conn, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	dial.enable(false)
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil || netTimeout(err) {
		t.Fatal("revoked session left open")
	}
	if _, err = open(); err == nil {
		t.Fatal("reopened after revoke")
	}
}
func netTimeout(err error) bool { e, ok := err.(net.Error); return ok && e.Timeout() }
func TestProfileValidation(t *testing.T) {
	f := transportProfile{Device: "1111111111111111", Service: "2222222222222222", Selection: "web:tcp:443", Ingress: 23456, UUID: "aaaaaaaa-aaaa-4aaa-baaa-aaaaaaaaaaaa", Certificate: "/fixture.pem", ForwardUUID: "aaaaaaaa-aaaa-4aaa-baaa-aaaaaaaaaaaa", Socks: 1080}
	if f.validate(f.Device) == nil {
		t.Fatal("shared credentials")
	}
	f.ForwardUUID = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
	if err := f.validate(f.Device); err != nil {
		t.Fatal(err)
	}
	f.Selection = "web:tcp:1080"
	if f.validate(f.Device) == nil {
		t.Fatal("reverse to forward listener")
	}
}

func TestChangeDuringDial(t *testing.T) {
	var gate connectionSet
	gate.enable(true)
	a, b := net.Pipe()
	defer b.Close()
	_, err := gate.open(func() (net.Conn, error) {
		gate.enable(false)
		gate.enable(true)
		return a, nil
	})
	if err == nil {
		t.Fatal("accepted a stale authorization after reconnect")
	}
	b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = b.Read(make([]byte, 1)); err == nil || netTimeout(err) {
		t.Fatal("unfinished dial not closed")
	}
}

func TestIndependentCredentials(t *testing.T) {
	b := bridge{gate: &controlledDialer{}, profile: transportProfile{
		ForwardUUID: "aaaaaaaa-aaaa-4aaa-baaa-aaaaaaaaaaaa", Service: "1111111111111111", Selection: "web:tcp:443",
	}}
	allowed := []service{{ID: b.profile.Service, Alias: "web", Kind: "tcp", Port: 443}}
	b.reconcile(allowed, true)
	if b.gate.active == nil || b.gate.forward.active == nil {
		t.Fatal("roles not enabled")
	}
	allowed[0].Port = 444
	b.reconcile(allowed, true)
	if b.gate.active != nil || b.gate.forward.active == nil {
		t.Fatal("service mismatch affected the wrong role")
	}
	b.reconcile(nil, false)
	if b.gate.active != nil || b.gate.forward.active != nil {
		t.Fatal("device authorization lost")
	}
}
