package container

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
)

const (
	IPForwardFile = "/proc/sys/net/ipv4/ip_forward"
	StartIP       = 2
)

// Bridge is the host-side virtual switch every container is plugged into.
type Bridge struct {
	Name   string
	IP     string // the bridge's own address, which containers use as gateway
	Subnet string
}

var DefaultBridge = Bridge{Name: "orca0", IP: "10.200.0.1/24", Subnet: "10.200.0.0/24"}

func RunCmd(name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("command failed: %s %v: %v", name, args, err)
	}
}

func RunCmdSilent(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}

// Endpoint is one container's plug into the bridge: a veth pair whose
// inner end is eth0 inside the container's network namespace.
type Endpoint struct {
	ContainerID string
	IP          string
	Ports       string
}

func (e *Endpoint) netns() string {
	id := e.ContainerID
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}

func (br Bridge) Attach(id, ports string) *Endpoint {
	br.Ensure()

	e := &Endpoint{ContainerID: id, Ports: ports}
	name := e.netns()

	RunCmd("ip", "netns", "add", name)

	hostVeth := fmt.Sprintf("veth-%s", name)

	peerVeth := fmt.Sprintf("vpeer-%s", name)
	RunCmd("ip", "link", "add", hostVeth, "type", "veth", "peer", "name", peerVeth)

	RunCmd("ip", "link", "set", peerVeth, "netns", name)
	RunCmd("ip", "netns", "exec", name, "ip", "link", "set", peerVeth, "name", "eth0")

	RunCmd("ip", "link", "set", hostVeth, "master", br.Name)
	RunCmd("ip", "link", "set", hostVeth, "up")

	ip := AllocateIP()
	e.IP = strings.Split(ip, "/")[0]
	SetupPortMapping(e.IP, ports)

	RunCmd("ip", "netns", "exec", name,
		"ip", "addr", "add", ip, "dev", "eth0")

	RunCmd("ip", "netns", "exec", name,
		"ip", "link", "set", "eth0", "up")

	RunCmd("ip", "netns", "exec", name,
		"ip", "link", "set", "lo", "up")

	gateway := strings.Split(br.IP, "/")[0]

	RunCmd("ip", "netns", "exec", name,
		"ip", "route", "add", "default", "via", gateway)
	return e
}

func (br Bridge) Ensure() {
	if err := exec.Command("ip", "link", "show", br.Name).Run(); err != nil {
		RunCmd("ip", "link", "add", "name", br.Name, "type", "bridge")
		RunCmd("ip", "addr", "add", br.IP, "dev", br.Name)
		RunCmd("ip", "link", "set", br.Name, "up")
	}

	if err := os.WriteFile(IPForwardFile, []byte("1"), 0644); err != nil {
		log.Printf("Warning: could not enable ip_forward: %v", err)
	}

	_ = RunCmdSilent("sysctl", "-w", "net.ipv4.conf.all.route_localnet=1")
	_ = RunCmdSilent("sysctl", "-w", "net.ipv4.conf."+br.Name+".route_localnet=1")

	_ = RunCmdSilent("iptables", "-t", "nat", "-N", "ORCA-DNAT")

	AddRuleIfMissing("nat", "OUTPUT",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)

	AddRuleIfMissing("nat", "PREROUTING",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)

	br.forwardRules()
	br.masquerade()
}

func (br Bridge) forwardRules() {
	b := br.Name
	AddRuleIfMissing("filter", "FORWARD", "-i", b, "-o", b, "-j", "ACCEPT")
	AddRuleIfMissing("filter", "FORWARD", "-i", b, "!", "-o", b, "-j", "ACCEPT")
	AddRuleIfMissing("filter", "FORWARD", "-o", b, "-j", "ACCEPT")
}

func (br Bridge) masquerade() {
	// container traffic going outbound
	AddRuleIfMissing("nat", "POSTROUTING",
		"-s", br.Subnet, "!", "-o", br.Name, "-j", "MASQUERADE")

	// masquerade traffic originating from host localhost to the container
	AddRuleIfMissing("nat", "POSTROUTING",
		"-o", br.Name, "-m", "addrtype", "--src-type", "LOCAL", "-j", "MASQUERADE")
}

func SetupPortMapping(containerIP, portMap string) {
	if portMap == "" {
		return
	}

	ports := strings.Split(portMap, ":")
	if len(ports) != 2 {
		log.Fatalf("port mapping must provide two ports in form 'hostPort:ContainerPort'")
	}

	hostPort, containerPort := ports[0], ports[1]
	target := containerIP + ":" + containerPort
	portChain := fmt.Sprintf("ORCA-P-%s", hostPort)

	_ = RunCmdSilent("iptables", "-t", "nat", "-N", portChain)
	_ = RunCmdSilent("iptables", "-t", "nat", "-F", portChain)

	AddRuleIfMissing("nat", "ORCA-DNAT", "-p", "tcp", "--dport", hostPort, "-j", portChain)

	RunCmd("iptables",
		"-t", "nat",
		"-I", portChain, "1",
		"-p", "tcp",
		"-j", "DNAT",
		"--to-destination", target,
	)
}

func AddRuleIfMissing(table, chain string, rule ...string) {
	args := append([]string{"-t", table, "-C", chain}, rule...)
	if err := RunCmdSilent("iptables", args...); err == nil {
		return
	}
	args = append([]string{"-t", table, "-I", chain, "1"}, rule...)
	RunCmd("iptables", args...)
}

func AllocateIP() string {
	used := make(map[int]bool)
	entries, err := os.ReadDir("/var/run/netns")
	if err == nil {
		for _, entry := range entries {
			ns := entry.Name()
			if ns == "" || ns == "default" {
				continue
			}

			out, err := exec.Command("ip", "netns", "exec", ns,
				"ip", "-o", "-4", "addr", "show", "dev", "eth0").Output()

			if err != nil {
				continue
			}

			fields := strings.Fields(string(out))
			for i, f := range fields {
				if f == "inet" && i+1 < len(fields) {
					var octet int
					if _, err := fmt.Sscanf(fields[i+1], "10.200.0.%d", &octet); err == nil {
						used[octet] = true
					}
				}
			}
		}
	}

	for octet := StartIP; octet <= 254; octet++ {
		if !used[octet] {
			return fmt.Sprintf("10.200.0.%d/24", octet)
		}
	}

	log.Fatalf("Subnet exhausted! Too many containers.")
	return ""
}

func (e *Endpoint) Detach() {
	name := e.netns()
	portMap := e.Ports
	vethHost := fmt.Sprintf("veth-%s", name)
	_ = RunCmdSilent("ip", "link", "del", vethHost)
	_ = RunCmdSilent("ip", "netns", "del", name)

	if portMap != "" {
		ports := strings.Split(portMap, ":")
		if len(ports) != 2 {
			log.Printf("Warning: invalid port mapping format: %s", portMap)
			return
		}
		hostPort := ports[0]

		// remove the link from the main chain first
		portChain := fmt.Sprintf("ORCA-P-%s", hostPort)
		_ = RunCmdSilent("iptables",
			"-t", "nat",
			"-D", "ORCA-DNAT",
			"-p", "tcp",
			"--dport", hostPort,
			"-j", portChain,
		)
		_ = RunCmdSilent("iptables", "-t", "nat", "-F", portChain)
		_ = RunCmdSilent("iptables", "-t", "nat", "-X", portChain)
	}
}

func (br Bridge) Teardown() {
	entries, _ := os.ReadDir("/var/run/netns")
	for _, e := range entries {
		ns := e.Name()
		if ns == "default" {
			continue
		}
		vethHost := fmt.Sprintf("veth-%s", ns[:min(8, len(ns))])
		_ = RunCmdSilent("ip", "link", "del", vethHost)
		_ = RunCmdSilent("ip", "netns", "del", ns)
	}

	b := br.Name

	_ = RunCmdSilent("iptables",
		"-t", "nat",
		"-D", "PREROUTING",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)

	_ = RunCmdSilent("iptables",
		"-t", "nat",
		"-D", "OUTPUT",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)
	_ = RunCmdSilent("iptables", "-t", "nat", "-F", "ORCA-DNAT")
	_ = RunCmdSilent("iptables", "-t", "nat", "-X", "ORCA-DNAT")

	_ = RunCmdSilent("iptables",
		"-t", "nat",
		"-D", "POSTROUTING", "-s", br.Subnet,
		"!", "-o", b,
		"-j", "MASQUERADE",
	)

	_ = RunCmdSilent("iptables",
		"-t", "nat",
		"-D", "POSTROUTING",
		"-o", b,
		"-m", "addrtype",
		"--src-type", "LOCAL",
		"-j", "MASQUERADE",
	)

	_ = RunCmdSilent("iptables", "-D", "FORWARD", "-i", b, "-o", b, "-j", "ACCEPT")
	_ = RunCmdSilent("iptables", "-D", "FORWARD", "-i", b, "!", "-o", b, "-j", "ACCEPT")
	_ = RunCmdSilent("iptables", "-D", "FORWARD", "-o", b, "-j", "ACCEPT")

	_ = RunCmdSilent("ip", "link", "del", b)
}
