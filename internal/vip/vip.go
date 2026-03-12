// Package vip provides functionality to manage Virtual IPs (VIPs) on network interfaces.
package vip

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"

	"github.com/mdlayher/arp"
	"github.com/mdlayher/ethernet"
	"github.com/vishvananda/netlink"
)

func DelVIP(ifaceName, vipAddr string) error {
	link, err := netlink.LinkByName(ifaceName)
	if err != nil {
		return fmt.Errorf("interface %s not found: %w", ifaceName, err)
	}

	addr, err := netlink.ParseAddr(vipAddr + "/32")
	if err != nil {
		return fmt.Errorf("invalid CIDR: %w", err)
	}

	if err := netlink.AddrDel(link, addr); err != nil {
		if errors.Is(err, syscall.EADDRNOTAVAIL) {
			return nil
		}
		return err
	}

	return nil
}

func AddVIP(ifaceName, vipAddr string) error {
	link, err := netlink.LinkByName(ifaceName)
	if err != nil {
		return fmt.Errorf("interface %s not found: %w", ifaceName, err)
	}

	addr, err := netlink.ParseAddr(vipAddr + "/32")
	if err != nil {
		return fmt.Errorf("invalid CIDR: %w", err)
	}

	// Assign IP to interface
	if err := netlink.AddrAdd(link, addr); err != nil {
		if !errors.Is(err, syscall.EEXIST) {
			return fmt.Errorf("failed to add IP: %w", err)
		}
	}

	// Broadcast ARP
	ip, err := netip.ParseAddr(addr.IP.String())
	if err != nil {
		return fmt.Errorf("invalid parsed VIP IP: %w", err)
	}

	if !ip.Is4() {
		return nil
	}

	return sendGARP(ifaceName, ip)
}

func sendGARP(ifaceName string, vip netip.Addr) error {
	ifi, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return fmt.Errorf("interface error: %w", err)
	}

	client, err := arp.Dial(ifi)
	if err != nil {
		return fmt.Errorf("arp dial error: %w", err)
	}
	defer func() { _ = client.Close() }()

	pkt, err := arp.NewPacket(
		arp.OperationReply,
		ifi.HardwareAddr,
		vip,
		ethernet.Broadcast,
		vip,
	)
	if err != nil {
		return fmt.Errorf("packet creation error: %w", err)
	}

	return client.WriteTo(pkt, ethernet.Broadcast)
}
