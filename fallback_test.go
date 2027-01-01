package main

import (
	"context"
	"net"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
)

func TestFallbackAndRecovery(t *testing.T) {
	listen := func(address string) net.Listener {
		l, err := net.Listen("tcp4", address)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	primary := listen("127.0.0.1:0")
	backup := listen("127.0.0.1:0")
	defer backup.Close()
	first := primary.Addr().String()
	dst := xnet.TCPDestination(xnet.LocalHostIP, xnet.Port(primary.Addr().(*net.TCPAddr).Port))
	dial := controlledDialer{portal: first, backups: []xnet.Destination{xnet.TCPDestination(xnet.LocalHostIP, xnet.Port(backup.Addr().(*net.TCPAddr).Port))}}
	dial.enable(true)
	defer dial.enable(false)
	check := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		c, err := dial.Dial(ctx, nil, dst, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if c.RemoteAddr().String() != want {
			t.Fatalf("got %s", c.RemoteAddr())
		}
	}
	check(first)
	primary.Close()
	check(backup.Addr().String())
	primary = listen(first)
	defer primary.Close()
	check(first)
	dial.enable(false)
	if _, err := dial.Dial(context.Background(), nil, dst, nil); err == nil {
		t.Fatal("fallback bypassed revocation")
	}
}
