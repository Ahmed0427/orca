package container

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const (
	ipForwardFile = "/proc/sys/net/ipv4/ip_forward"
	firstIP       = 2
)

// Bridge is the host-side virtual switch every container is plugged into.
type Bridge struct {
	Name   string
	IP     string // the bridge's own address, which containers use as gateway
	Subnet string
}

var DefaultBridge = Bridge{Name: "orca0", IP: "10.200.0.1/24", Subnet: "10.200.0.0/24"}

func runCmd(name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("command failed: %s %v: %v", name, args, err)
	}
}

func runCmdSilent(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}

// endpoint is one container's plug into the bridge: a veth pair whose
// inner end is eth0 inside the container's network namespace.
type endpoint struct {
	ContainerID string
	IP          string
	Ports       string
}

func (e *endpoint) netns() string {
	id := e.ContainerID
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}

func (br Bridge) attach(id, ports string) *endpoint {
	br.ensure()

	e := &endpoint{ContainerID: id, Ports: ports}
	name := e.netns()

	runCmd("ip", "netns", "add", name)

	hostVeth := fmt.Sprintf("veth-%s", name)

	peerVeth := fmt.Sprintf("vpeer-%s", name)
	runCmd("ip", "link", "add", hostVeth, "type", "veth", "peer", "name", peerVeth)

	runCmd("ip", "link", "set", peerVeth, "netns", name)
	runCmd("ip", "netns", "exec", name, "ip", "link", "set", peerVeth, "name", "eth0")

	runCmd("ip", "link", "set", hostVeth, "master", br.Name)
	runCmd("ip", "link", "set", hostVeth, "up")

	e.IP = allocateIP()
	setupPortMapping(e.IP, ports)

	runCmd("ip", "netns", "exec", name,
		"ip", "addr", "add", e.IP+"/24", "dev", "eth0")

	runCmd("ip", "netns", "exec", name,
		"ip", "link", "set", "eth0", "up")

	runCmd("ip", "netns", "exec", name,
		"ip", "link", "set", "lo", "up")

	gateway := strings.Split(br.IP, "/")[0]

	runCmd("ip", "netns", "exec", name,
		"ip", "route", "add", "default", "via", gateway)
	return e
}

func (br Bridge) ensure() {
	if err := exec.Command("ip", "link", "show", br.Name).Run(); err != nil {
		runCmd("ip", "link", "add", "name", br.Name, "type", "bridge")
		runCmd("ip", "addr", "add", br.IP, "dev", br.Name)
		runCmd("ip", "link", "set", br.Name, "up")
	}

	if err := os.WriteFile(ipForwardFile, []byte("1"), 0644); err != nil {
		log.Printf("Warning: could not enable ip_forward: %v", err)
	}

	_ = runCmdSilent("sysctl", "-w", "net.ipv4.conf.all.route_localnet=1")
	_ = runCmdSilent("sysctl", "-w", "net.ipv4.conf."+br.Name+".route_localnet=1")

	_ = runCmdSilent("iptables", "-t", "nat", "-N", "ORCA-DNAT")

	addRuleIfMissing("nat", "OUTPUT",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)

	addRuleIfMissing("nat", "PREROUTING",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)

	br.forwardRules()
	br.masquerade()
}

func (br Bridge) forwardRules() {
	b := br.Name
	addRuleIfMissing("filter", "FORWARD", "-i", b, "-o", b, "-j", "ACCEPT")
	addRuleIfMissing("filter", "FORWARD", "-i", b, "!", "-o", b, "-j", "ACCEPT")
	addRuleIfMissing("filter", "FORWARD", "-o", b, "-j", "ACCEPT")
}

func (br Bridge) masquerade() {
	// container traffic going outbound
	addRuleIfMissing("nat", "POSTROUTING",
		"-s", br.Subnet, "!", "-o", br.Name, "-j", "MASQUERADE")

	// masquerade traffic originating from host localhost to the container
	addRuleIfMissing("nat", "POSTROUTING",
		"-o", br.Name, "-m", "addrtype", "--src-type", "LOCAL", "-j", "MASQUERADE")
}

func setupPortMapping(containerIP, portMap string) {
	if portMap == "" {
		return
	}

	hostPort, containerPort, ok := splitPorts(portMap)
	if !ok {
		log.Fatalf("port mapping must provide two ports in form 'hostPort:ContainerPort'")
	}

	target := containerIP + ":" + containerPort
	chain := portChain(hostPort)

	_ = runCmdSilent("iptables", "-t", "nat", "-N", chain)
	_ = runCmdSilent("iptables", "-t", "nat", "-F", chain)

	addRuleIfMissing("nat", "ORCA-DNAT", "-p", "tcp", "--dport", hostPort, "-j", chain)

	runCmd("iptables",
		"-t", "nat",
		"-I", chain, "1",
		"-p", "tcp",
		"-j", "DNAT",
		"--to-destination", target,
	)
}

func addRuleIfMissing(table, chain string, rule ...string) {
	args := append([]string{"-t", table, "-C", chain}, rule...)
	if err := runCmdSilent("iptables", args...); err == nil {
		return
	}
	args = append([]string{"-t", table, "-I", chain, "1"}, rule...)
	runCmd("iptables", args...)
}

// allocateIP returns the first address not used by a running container.
func allocateIP() string {
	used := map[string]bool{}
	ids, err := IDs()
	if err != nil {
		log.Fatalf("failed to list containers: %v", err)
	}
	for _, id := range ids {
		c, err := Load(id)
		if err != nil || c.ExitCode != nil || c.IP == "" {
			continue
		}
		// Pid 0 means it's still starting; a dead PID means its IP is free
		if c.Pid == 0 || syscall.Kill(c.Pid, 0) == nil {
			used[c.IP] = true
		}
	}

	for octet := firstIP; octet <= 254; octet++ {
		ip := fmt.Sprintf("10.200.0.%d", octet)
		if !used[ip] {
			return ip
		}
	}
	log.Fatalf("Subnet exhausted! Too many containers.")
	return ""
}

func (e *endpoint) detach() {
	name := e.netns()
	vethHost := fmt.Sprintf("veth-%s", name)
	_ = runCmdSilent("ip", "link", "del", vethHost)
	_ = runCmdSilent("ip", "netns", "del", name)

	hostPort, _, ok := splitPorts(e.Ports)
	if !ok {
		return
	}
	// remove the link from the main chain first
	chain := portChain(hostPort)
	_ = runCmdSilent("iptables",
		"-t", "nat",
		"-D", "ORCA-DNAT",
		"-p", "tcp",
		"--dport", hostPort,
		"-j", chain,
	)
	_ = runCmdSilent("iptables", "-t", "nat", "-F", chain)
	_ = runCmdSilent("iptables", "-t", "nat", "-X", chain)
}

// splitPorts parses "hostPort:containerPort".
func splitPorts(portMap string) (hostPort, containerPort string, ok bool) {
	hostPort, containerPort, ok = strings.Cut(portMap, ":")
	return hostPort, containerPort, ok && hostPort != "" && containerPort != "" &&
		!strings.Contains(containerPort, ":")
}

// portChain names the iptables chain that forwards hostPort. Setup and
// cleanup must agree on it, or cleanup leaves the rule behind.
func portChain(hostPort string) string { return "ORCA-P-" + hostPort }

// Teardown removes the bridge and orca's iptables rules. Containers
// must be removed first; each one deletes its own namespace and veth.
func (br Bridge) Teardown() {
	b := br.Name

	_ = runCmdSilent("iptables",
		"-t", "nat",
		"-D", "PREROUTING",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)

	_ = runCmdSilent("iptables",
		"-t", "nat",
		"-D", "OUTPUT",
		"-m", "addrtype",
		"--dst-type", "LOCAL",
		"-j", "ORCA-DNAT",
	)
	_ = runCmdSilent("iptables", "-t", "nat", "-F", "ORCA-DNAT")
	_ = runCmdSilent("iptables", "-t", "nat", "-X", "ORCA-DNAT")

	_ = runCmdSilent("iptables",
		"-t", "nat",
		"-D", "POSTROUTING", "-s", br.Subnet,
		"!", "-o", b,
		"-j", "MASQUERADE",
	)

	_ = runCmdSilent("iptables",
		"-t", "nat",
		"-D", "POSTROUTING",
		"-o", b,
		"-m", "addrtype",
		"--src-type", "LOCAL",
		"-j", "MASQUERADE",
	)

	_ = runCmdSilent("iptables", "-D", "FORWARD", "-i", b, "-o", b, "-j", "ACCEPT")
	_ = runCmdSilent("iptables", "-D", "FORWARD", "-i", b, "!", "-o", b, "-j", "ACCEPT")
	_ = runCmdSilent("iptables", "-D", "FORWARD", "-o", b, "-j", "ACCEPT")

	_ = runCmdSilent("ip", "link", "del", b)
}
