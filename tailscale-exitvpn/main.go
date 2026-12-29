package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"tailscale.com/ipn"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tsnet"
	"tailscale.com/types/nettype"
	tsnetstack "tailscale.com/wgengine/netstack"
)

const (
	tcpLinger   = 30 * time.Second
	dialTimeout = 15 * time.Second
	udpIdle     = 2 * time.Minute
	mtu         = 1280
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	vpn, err := dialVPN("/config/wg.conf")
	if err != nil {
		log.Fatal(err)
	}

	srv := &tsnet.Server{Dir: "/data", Hostname: "exitvpn"}
	defer srv.Close()
	if err := serve(ctx, srv, vpn); err != nil {
		log.Fatal(err)
	}

	log.Print("exit node is up")
	<-ctx.Done()
}

func dialVPN(path string) (*netstack.Net, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	conf := map[string]string{}
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(line, "=")
		conf[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}

	var addrs []netip.Addr
	for address := range strings.SplitSeq(conf["Address"], ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(address))
		if err != nil {
			return nil, err
		}
		addrs = append(addrs, prefix.Addr())
	}

	endpoint, err := net.ResolveUDPAddr("udp", conf["Endpoint"])
	if err != nil {
		return nil, err
	}

	tun, vpn, err := netstack.CreateNetTUN(addrs, nil, mtu)
	if err != nil {
		return nil, err
	}

	uapi := fmt.Sprintf("private_key=%s\npublic_key=%s\n", keyHex(conf["PrivateKey"]), keyHex(conf["PublicKey"]))
	if psk := conf["PresharedKey"]; psk != "" {
		uapi += fmt.Sprintf("preshared_key=%s\n", keyHex(psk))
	}

	uapi += fmt.Sprintf("endpoint=%s\npersistent_keepalive_interval=15\nallowed_ip=0.0.0.0/0\nallowed_ip=::/0\n", endpoint)
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, ""))
	if err := dev.IpcSet(uapi); err != nil {
		return nil, err
	}

	return vpn, dev.Up()
}

func keyHex(key string) string {
	raw, _ := base64.StdEncoding.DecodeString(key)
	return hex.EncodeToString(raw)
}

func serve(ctx context.Context, srv *tsnet.Server, vpn *netstack.Net) error {
	if err := srv.Start(); err != nil {
		return err
	}

	srv.RegisterFallbackTCPHandler(func(_, dst netip.AddrPort) (func(net.Conn), bool) {
		return func(client net.Conn) {
			proxy(vpn, "tcp", dst, client, copyTCP)
			time.Sleep(tcpLinger)
		}, true
	})

	ns := srv.Sys().Netstack.Get().(*tsnetstack.Impl)
	ns.GetUDPHandlerForFlow = func(_, dst netip.AddrPort) (func(nettype.ConnPacketConn), bool) {
		return func(client nettype.ConnPacketConn) {
			proxy(vpn, "udp", dst, client, copyUDP)
		}, true
	}

	if _, err := srv.Up(ctx); err != nil {
		return err
	}

	client, err := srv.LocalClient()
	if err != nil {
		return err
	}

	_, err = client.EditPrefs(ctx, &ipn.MaskedPrefs{
		Prefs:              ipn.Prefs{AdvertiseRoutes: tsaddr.ExitRoutes()},
		AdvertiseRoutesSet: true,
	})
	return err
}

func proxy(vpn *netstack.Net, network string, dst netip.AddrPort, client net.Conn, copyConn func(dst, src net.Conn) error) {
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()

	remote, err := vpn.DialContext(ctx, network, dst.String())
	if err != nil {
		return
	}
	defer remote.Close()

	var wg sync.WaitGroup
	forward := func(dst, src net.Conn) {
		if copyConn(dst, src) != nil {
			dst.Close()
			src.Close()
		}
	}

	wg.Go(func() { forward(remote, client) })
	wg.Go(func() { forward(client, remote) })

	wg.Wait()
}

func copyTCP(dst, src net.Conn) error {
	if _, err := io.Copy(dst, src); err != nil {
		return err
	}

	return dst.(nettype.HalfCloser).CloseWrite()
}

func copyUDP(dst, src net.Conn) error {
	buf := make([]byte, 65535)
	for {
		deadline := time.Now().Add(udpIdle)
		src.SetReadDeadline(deadline)
		dst.SetReadDeadline(deadline)

		n, err := src.Read(buf)
		if err != nil {
			return err
		}

		if _, err := dst.Write(buf[:n]); err != nil {
			return err
		}
	}
}
