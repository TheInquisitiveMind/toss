package main

import (
	"errors"
	"net"
	"os"
	"strings"
)

func lanIP() (string, error) {
	if value := strings.TrimSpace(os.Getenv("TOSS_IP")); value != "" {
		ip := net.ParseIP(value).To4()
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
			return "", errors.New("TOSS_IP must be the IPv4 address of a network adapter")
		}
		return ip.String(), nil
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	var best string
	bestScore := -1
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLinkLocalUnicast()) {
				continue
			}
			score := interfaceScore(iface.Name)
			if ip.IsPrivate() {
				score++
			}
			if score > bestScore {
				best, bestScore = ip.String(), score
			}
		}
	}
	if best == "" {
		return "", errors.New("no LAN address found. Connect the laptop to Wi-Fi or set TOSS_IP to its adapter's address")
	}
	return best, nil
}

func interfaceScore(name string) int {
	name = strings.ToLower(name)
	switch {
	case strings.HasPrefix(name, "wl"), strings.Contains(name, "wi-fi"), strings.Contains(name, "wifi"), name == "en0":
		return 4
	case strings.HasPrefix(name, "en"), strings.HasPrefix(name, "eth"):
		return 2
	default:
		return 0
	}
}
