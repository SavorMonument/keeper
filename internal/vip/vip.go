// Package vip provides functionality to manage Virtual IPs (VIPs) on network interfaces.
package vip

import (
	"fmt"
	"net"
	"net/netip"

	"github.com/mdlayher/arp"
	"github.com/mdlayher/ethernet"
	"github.com/vishvananda/netlink"
)

func DelVIP(ifaceName, vipAddr string) error {
	link, err := netlink.LinkByName(ifaceName)
	if err != nil {
		return fmt.Errorf("interface %s not found: %w", ifaceName, err)
	}

	addr, err := netlink.ParseAddr(vipAddr + "/32") // e.g., "192.168.1.50/24"
	if err != nil {
		return fmt.Errorf("invalid CIDR: %w", err)
	}

	return netlink.AddrDel(link, addr)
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

	// 1. Assign IP to interface
	if err := netlink.AddrAdd(link, addr); err != nil {
		return fmt.Errorf("failed to add IP: %w", err)
	}

	// 2. Broadcast Gratuitous ARP
	// We use netip for the ARP client's specific address format
	ip, _ := netip.ParseAddr(addr.IP.String())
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
