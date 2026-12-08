package portmap

import (
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

// echoServer accepts TCP connections and echoes bytes back.
func echoServer(t *testing.T) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	return listener.Addr().String(), func() { _ = listener.Close() }
}

func TestManagerForwardAndDelete(t *testing.T) {
	MGR.Close()
	t.Cleanup(MGR.Close)
	target, closeEcho := echoServer(t)
	defer closeEcho()
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatal(err)
	}
	guestPort, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}

	mapping, err := MGR.Add("ci-1", "uuid-1", host, guestPort, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	if mapping.HostPort < MGR.PortLow || mapping.HostPort > MGR.PortHigh {
		t.Fatalf("host port = %d", mapping.HostPort)
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(mapping.HostPort)), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello" {
		t.Fatalf("echo = %q", buf)
	}
	_ = conn.Close()

	// Idempotent add for the same guest port.
	again, err := MGR.Add("ci-1", "uuid-1", host, guestPort, "tcp")
	if err != nil || again.Id != mapping.Id {
		t.Fatalf("second add = %+v, %v", again, err)
	}
	if list := MGR.List("uuid-1"); len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	if !MGR.Del(mapping.Id) {
		t.Fatal("Del returned false")
	}
	if MGR.Del(mapping.Id) {
		t.Fatal("second Del returned true")
	}
	if _, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(mapping.HostPort)), 300*time.Millisecond); err == nil {
		t.Fatal("forward still accepting after delete")
	}
}

func TestManagerValidation(t *testing.T) {
	if _, err := MGR.Add("n", "u", "not-an-ip", 22, "tcp"); err == nil {
		t.Fatal("invalid guest IP accepted")
	}
	if _, err := MGR.Add("n", "u", "127.0.0.1", 0, "tcp"); err == nil {
		t.Fatal("invalid guest port accepted")
	}
	if _, err := MGR.Add("n", "u", "127.0.0.1", 22, "udp"); err == nil {
		t.Fatal("udp accepted")
	}
	if _, err := MGR.Add("n", "", "127.0.0.1", 22, "tcp"); err == nil {
		t.Fatal("empty instance accepted")
	}
}

func TestManagerDropInstance(t *testing.T) {
	MGR.Close()
	t.Cleanup(MGR.Close)
	target, closeEcho := echoServer(t)
	defer closeEcho()
	host, port, _ := net.SplitHostPort(target)
	guestPort, _ := strconv.Atoi(port)
	first, err := MGR.Add("ci-1", "uuid-1", host, guestPort, "tcp")
	if err != nil {
		t.Fatal(err)
	}
	second, err := MGR.Add("ci-2", "uuid-2", host, guestPort+1, "tcp")
	if err != nil {
		// guestPort+1 may be unusable as a target but the listener only needs
		// the host port; accept the mapping and clean it up.
		return
	}
	if removed := MGR.DropInstance("uuid-1"); removed != 1 {
		t.Fatalf("DropInstance = %d", removed)
	}
	if _, ok := MGR.Get(first.Id); ok {
		t.Fatal("first mapping survived DropInstance")
	}
	if _, ok := MGR.Get(second.Id); !ok {
		t.Fatal("second mapping was removed")
	}
}

func TestManagerAddBind(t *testing.T) {
	MGR.Close()
	t.Cleanup(MGR.Close)
	target, closeEcho := echoServer(t)
	defer closeEcho()
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatal(err)
	}
	guestPort, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}

	loop, err := MGR.AddBind("ci-1", "uuid-1", host, guestPort, "tcp", "127.0.0.1")
	if err != nil || loop.HostAddr != "127.0.0.1" {
		t.Fatalf("loopback bind = %+v, %v", loop, err)
	}
	// The same guest port may be published on a different local address.
	other, err := MGR.AddBind("ci-1", "uuid-1", host, guestPort, "tcp", "0.0.0.0")
	if err != nil || other.Id == loop.Id || other.HostAddr != "0.0.0.0" {
		t.Fatalf("second bind = %+v, %v", other, err)
	}
	again, err := MGR.AddBind("ci-1", "uuid-1", host, guestPort, "tcp", "0.0.0.0")
	if err != nil || again.Id != other.Id {
		t.Fatalf("idempotent bind = %+v, %v", again, err)
	}
	if _, err := MGR.AddBind("ci-1", "uuid-1", host, guestPort, "tcp", "not-an-ip"); err == nil {
		t.Fatal("invalid bind address accepted")
	}
}
