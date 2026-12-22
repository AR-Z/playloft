package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/grandcat/zeroconf"
)

// Hosts announce themselves with this Bonjour type; the iPhone app looks for it too.
const serviceType = "_playloft._tcp"

type Discovery struct {
	id  string
	srv *zeroconf.Server
}

type Peer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func startDiscovery(name, id string, port int) *Discovery {
	d := &Discovery{id: id}
	srv, err := zeroconf.Register(name, serviceType, "local.", port, []string{"id=" + id}, nil)
	if err != nil {
		log.Printf("other devices will not find this host by themselves: %v", err)
		return d
	}
	d.srv = srv
	return d
}

func (d *Discovery) stop() {
	if d.srv != nil {
		d.srv.Shutdown()
	}
}

func (d *Discovery) peers(ctx context.Context) []Peer {
	out := []Peer{}
	res, err := zeroconf.NewResolver(nil)
	if err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	found := make(chan *zeroconf.ServiceEntry)
	if err := res.Browse(ctx, serviceType, "local.", found); err != nil {
		return out
	}
	for {
		select {
		case <-ctx.Done():
			return out
		case e, ok := <-found:
			if !ok {
				return out
			}
			if slices.Contains(e.Text, "id="+d.id) || len(e.AddrIPv4) == 0 {
				continue
			}
			out = append(out, Peer{strings.ReplaceAll(e.Instance, `\ `, " "), fmt.Sprintf("http://%s:%d", e.AddrIPv4[0], e.Port)})
		}
	}
}

// lanIPs lists this computer's addresses, the one that reaches the network first.
func lanIPs() []string {
	out := []string{}
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // picks a route, sends nothing
		out = append(out, c.LocalAddr().(*net.UDPAddr).IP.String())
		c.Close()
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		n := strings.ToLower(i.Name)
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 ||
			strings.Contains(n, "vethernet") || strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "veth") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || ipn.IP.IsLinkLocalUnicast() {
				continue
			}
			if s := ipn.IP.String(); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}
