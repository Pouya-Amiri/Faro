package tailcat

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func TestRoomDirectTransportIntegration(t *testing.T) {
	if os.Getenv("FARO_TAILCAT_INTEGRATION") != "1" {
		t.Skip("set FARO_TAILCAT_INTEGRATION=1 for live rendezvous")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			io.Copy(conn, conn)
		}
	}()
	// A room started again with its saved identity keeps its address, so
	// invites made for it keep working.
	roomCtx, stopRoom := context.WithCancel(ctx)
	address, identity, err := StartRoom(roomCtx, listener.Addr().String(), RoomIdentity{})
	if err != nil {
		t.Fatal(err)
	}
	if identity.Key == "" || identity.PresharedKey == "" || identity.Region == nil {
		t.Fatalf("the room's identity was not returned: %+v", identity)
	}
	stopRoom()
	time.Sleep(time.Second)
	// The identity is kept in a file between runs.
	saved, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	var restored RoomIdentity
	if err := json.Unmarshal(saved, &restored); err != nil {
		t.Fatal(err)
	}
	again, _, err := StartRoom(ctx, listener.Addr().String(), restored)
	if err != nil {
		t.Fatal(err)
	}
	if again != address {
		t.Fatalf("the room's address changed when it started again:\n%s\n%s", address, again)
	}
	conn, err := RoomDialer(address)(ctx, "tcp", "peer:8999")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = conn.Write([]byte("faro-peer")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 9)
	if _, err = io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "faro-peer" {
		t.Fatalf("unexpected echo %q", got)
	}
}
