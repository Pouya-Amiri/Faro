package tailcat

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	upstream "github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/wgengine/filter"
)

const roomPort = 8999

// RoomIdentity is what makes a room's Tailcat address: its node key, the
// pre-shared key and the relay region. Starting a room again with the same
// identity gives it the same address, so invites made for it still work.
type RoomIdentity struct {
	Key          string `json:"key"`
	PresharedKey string `json:"presharedKey"`
	// Region is the relay region the address names, as the address
	// describes it.
	Region *tailcfg.DERPRegion `json:"region,omitempty"`
}

// StartRoom forwards opaque TLS connections to the loopback Faro server.
// The private invite and pinned TLS authenticate room clients before hello.
// A zero identity starts the room with a new one; the identity it ran with
// is returned so it can be started again at the same address.
func StartRoom(ctx context.Context, address string, identity RoomIdentity) (string, RoomIdentity, error) {
	server := &upstream.Server{
		Region:         identity.Region,
		ServedTCPPorts: []filter.PortRange{{First: roomPort, Last: roomPort}},
		Logf:           discardLog,
		OnTCP: func(port uint16) func(net.Conn) {
			if port != roomPort {
				return nil
			}
			return func(peer net.Conn) {
				defer peer.Close()
				local, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
				if err != nil {
					return
				}
				defer local.Close()
				stop := context.AfterFunc(ctx, func() { peer.Close(); local.Close() })
				defer stop()
				done := make(chan struct{})
				go func() { io.Copy(local, peer); local.Close(); close(done) }()
				io.Copy(peer, local)
				peer.Close()
				<-done
			}
		},
	}
	if identity.Key != "" || identity.PresharedKey != "" {
		if err := server.Key.UnmarshalText([]byte(identity.Key)); err != nil {
			return "", RoomIdentity{}, fmt.Errorf("the room's saved identity is damaged: %w", err)
		}
		if err := server.PresharedKey.UnmarshalText([]byte(identity.PresharedKey)); err != nil {
			return "", RoomIdentity{}, fmt.Errorf("the room's saved identity is damaged: %w", err)
		}
	} else {
		server.Key, server.PresharedKey = key.NewNode(), upstream.NewPresharedKey()
	}
	startCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := startServer(startCtx, server); err != nil {
		return "", RoomIdentity{}, err
	}
	go func() { <-ctx.Done(); server.Close() }()
	endpoint := server.TailcatAddr()
	privateKey, _ := server.Key.MarshalText()
	presharedKey, _ := server.PresharedKey.MarshalText()
	started := RoomIdentity{Key: string(privateKey), PresharedKey: string(presharedKey), Region: identity.Region}
	// The relay region nearest now is kept for next time: another one
	// would change the address.
	if info, err := upstream.ParseAddr(endpoint); err == nil && len(info.Region) == 1 {
		started.Region = info.Region[0]
	}
	return string(endpoint), started, nil
}

// RoomDialer owns one ephemeral Tailcat client per Faro connection.
//
// Unlike shared media, the room connection does not wait for a direct path.
// It starts over Tailcat's DERP relay, which carries WireGuard packets it
// cannot read (the room's TLS, pinned by the invite, runs inside them), and
// Tailcat moves it to a direct UDP path by itself once NAT traversal
// succeeds. Room traffic is small: pings every few seconds, playback
// commands, chat and a queue of at most 64 KiB of text, well within the
// relay's rate limits. Guests behind carrier-grade or symmetric NAT can
// therefore still join; only file sharing needs the direct path.
func RoomDialer(address string) func(context.Context, string, string) (net.Conn, error) {
	if address == "" {
		return nil
	}
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		if _, err := upstream.ParseAddr(upstream.Addr(address)); err != nil {
			return nil, err
		}
		client := &upstream.Client{Server: upstream.Addr(address), Logf: discardLog}
		conn, err := client.DialTCPPort(ctx, roomPort)
		if err != nil {
			client.Close()
			return nil, err
		}
		return &roomConn{Conn: conn, client: client}, nil
	}
}

type roomConn struct {
	net.Conn
	client *upstream.Client
	once   sync.Once
}

func (c *roomConn) Close() error {
	var err error
	c.once.Do(func() { err = c.Conn.Close(); c.client.Close() })
	return err
}
