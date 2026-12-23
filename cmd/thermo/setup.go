package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

var (
	in       = bufio.NewReader(os.Stdin)
	userName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,30}$`)
	admin    string // the account that this setup created
)

// ask repeats a question until ok accepts the answer.
func ask(question, def string, ok func(string) error) error {
	if def != "" {
		question += " [" + def + "]"
	}
	for {
		fmt.Print(question + ": ")
		s, err := in.ReadString('\n')
		if err != nil {
			return err
		}
		if s = strings.TrimSpace(s); s == "" {
			s = def
		}
		if err := ok(s); err == nil {
			return nil
		} else {
			fmt.Println("  " + err.Error())
		}
	}
}

func tool(stdin, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin = strings.NewReader(stdin)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %s", name, strings.TrimSpace(string(out)))
	}
	return nil
}

// setup asks the few questions needed to get a router online. With -first it
// runs on the console of a new router, and does nothing on any other.
func setup(args []string) error {
	first := len(args) > 0 && args[0] == "-first"
	if first && disk.Confirmed() != 0 {
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("this needs root: use sudo thermo setup")
	}
	if first {
		fmt.Print("\nWelcome to thermopylae-os.\n\nThis is an EARLY ACCESS version, for testing. Do not depend on it, and keep\nanother router ready.\n\nPress Enter to set up this router. ")
		if _, err := in.ReadString('\n'); err != nil {
			return err
		}
		if disk.Confirmed() != 0 { // done on another console meanwhile
			return nil
		}
	}
	for {
		err := wizard()
		if err == nil || !first || errors.Is(err, io.EOF) {
			return err
		}
		fmt.Printf("\nThat did not work: %v\nStarting again.\n", err)
	}
}

func ports() (netd.Status, error) {
	var s netd.Status
	err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second)
	return s, err
}

func wizard() error {
	if err := account(); err != nil {
		return err
	}
	s, err := ports()
	if err != nil {
		return err
	}
	if len(s.Ports) < 2 {
		return errors.New("a router needs at least two network ports")
	}
	if s.Mode == "factory" { // a port that is off cannot tell whether a cable is plugged in
		for _, p := range s.Ports {
			tool("", "ip", "link", "set", "up", "dev", p.Name)
		}
		time.Sleep(3 * time.Second)
		if s, err = ports(); err != nil {
			return err
		}
	}
	fmt.Println("\nNetwork ports")
	def := ""
	for i, p := range s.Ports {
		cable := "no cable"
		if p.State == "UP" {
			cable = "connected"
			if def == "" {
				def = strconv.Itoa(i + 1)
			}
		}
		fmt.Printf("  %d) %-12s %s  %s\n", i+1, p.Name, p.MAC, cable)
	}
	wan := 0
	if err := ask("Which port goes to the internet?", def, func(a string) error {
		n, err := strconv.Atoi(a)
		if err != nil || n < 1 || n > len(s.Ports) {
			return errors.New("type one of the numbers above")
		}
		wan = n - 1
		return nil
	}); err != nil {
		return err
	}

	// IPv6 waits for the provider, and stays unused if it has none.
	w := config.WAN{Port: "wan1", Path: 1, Addressing: "dhcp", IPv6: config.IPv6Auto}
	if err := ask("Internet address, auto, or pppoe", "auto", func(a string) error {
		w.Address, w.Addressing = netip.Prefix{}, "dhcp"
		if a == "auto" {
			return nil
		}
		if a == "pppoe" {
			w.Addressing = "pppoe"
			return nil
		}
		p, err := netip.ParsePrefix(a)
		if err != nil || !p.Addr().Is4() {
			return errors.New("type auto, pppoe, or an address like 203.0.113.10/24")
		}
		w.Address, w.Addressing = p, "static"
		return nil
	}); err != nil {
		return err
	}
	if w.Addressing == "static" {
		if err := ask("Gateway", w.Address.Masked().Addr().Next().String(), func(a string) (err error) {
			w.Gateway, err = netip.ParseAddr(a)
			return err
		}); err != nil {
			return err
		}
	}
	if w.Addressing == "pppoe" {
		if err := ask("User name from your provider", "", func(a string) error {
			if w.Username = a; a == "" {
				return errors.New("your provider's letter has it")
			}
			return nil
		}); err != nil {
			return err
		}
		for w.Password == "" {
			if w.Password, err = hidden("Password from your provider"); err != nil {
				return err
			}
		}
	}
	if err := ask("VLAN number of the internet connection, or none", "none", func(a string) (err error) {
		if w.VLAN = 0; a == "none" {
			return nil
		}
		if w.VLAN, err = strconv.Atoi(a); err != nil || w.VLAN < 1 || w.VLAN > 4094 {
			return errors.New("type none, or a number from 1 to 4094 if your provider asks for one")
		}
		return nil
	}); err != nil {
		return err
	}
	lan := config.Network{Name: "lan", VLAN: 1, Management: true, IPv6: &config.NetIPv6{Subnet: 0}}
	if err := ask("LAN address of this router, for the new network it gives your devices", "192.168.10.1/24", func(a string) (err error) {
		lan.Address, err = netip.ParsePrefix(a)
		if err != nil || !lan.Address.Addr().Is4() || lan.Address.Bits() > 24 || lan.Address.Bits() < 16 {
			return errors.New("type an IPv4 address with a prefix from /16 to /24, like 192.168.10.1/24")
		}
		return nil
	}); err != nil {
		return err
	}
	base := lan.Address.Masked().Addr().As4()
	at := func(n byte) netip.Addr { b := base; b[3] = n; return netip.AddrFrom4(b) }
	lan.DHCP = &config.DHCP{Start: at(100), End: at(249)}
	if a := lan.Address.Addr(); !a.Less(lan.DHCP.Start) && !lan.DHCP.End.Less(a) {
		lan.DHCP = &config.DHCP{Start: at(2), End: at(99)}
	}

	c := config.Config{Version: 1, Networks: []config.Network{lan}, WANs: []config.WAN{w},
		DNS: config.DNS{TLSUpstreams: config.EncryptedDNS}}
	n := 1
	for i, p := range s.Ports {
		if i == wan {
			c.Ports = append(c.Ports, config.Port{Name: "wan1", MAC: p.MAC, Role: "wan"})
			continue
		}
		c.Ports = append(c.Ports, config.Port{Name: fmt.Sprintf("lan%d", n), MAC: p.MAC, Role: "lan", Network: "lan"})
		n++
	}
	fmt.Println("\nApplying...")
	var gen int
	if err := rpc.Call(rpc.Netd, "prepare", &c, &gen, slow); err != nil {
		return err
	}
	if err := commit(gen, 300); err != nil {
		return err
	}
	fmt.Print("Waiting for the internet connection")
	up := false
	for i := 0; i < 15 && !up; i++ {
		time.Sleep(2 * time.Second)
		fmt.Print(".")
		s, err := ports()
		up = err == nil && len(s.WANs) == 1 && s.WANs[0].Up && s.WANs[0].Address != ""
	}
	q, def := "\nThis router is online. Keep these settings? (y/n)", "y"
	if !up {
		q, def = "\nThere is no internet connection yet. Keep these settings anyway? (y/n)", "n"
	}
	keep := false
	if err := ask(q, def, func(a string) error {
		keep = a == "y" || a == "Y"
		if !keep && a != "n" && a != "N" {
			return errors.New("type y or n")
		}
		return nil
	}); err != nil {
		return err
	}
	if !keep {
		return errors.Join(rollback(nil), errors.New("the settings were not kept"))
	}
	if err := confirm(nil); err != nil {
		return err
	}
	tool("", "sync") // the new account must survive a power cut, too
	if admin != "" {
		if err := remote(); err != nil {
			return err
		}
		tool("", "sync")
	}
	who := cmp.Or(admin, "the administrator")
	fmt.Printf("\nDone. Plug a computer into one of the other ports. It gets an address by itself.\nThen open https://%s there and sign in as %s. The browser warns about the\ncertificate the first time, because the router made it itself.\n\n", lan.Address.Addr(), who)
	return nil
}

func hidden(question string) (string, error) {
	stty := func(a string) { c := exec.Command("stty", a); c.Stdin = os.Stdin; c.Run() }
	stty("-echo")
	defer stty("echo")
	fmt.Print(question + ": ")
	s, err := in.ReadString('\n')
	fmt.Println()
	return strings.TrimRight(s, "\r\n"), err
}

// hasAdministrator tells from passwd, shadow and group whether somebody can log
// in to the web interface: a person in the group wheel, with a password. A
// cloud's data often makes an account with only an SSH key.
func hasAdministrator(passwd, shadow, group string) bool {
	field := func(file, name string, n int) string {
		for line := range strings.Lines(file) {
			if f := strings.Split(strings.TrimSpace(line), ":"); f[0] == name && len(f) > n {
				return f[n]
			}
		}
		return ""
	}
	for line := range strings.Lines(passwd) {
		f := strings.Split(line, ":")
		if len(f) < 3 {
			continue
		}
		id, _ := strconv.Atoi(f[2])
		hash := field(shadow, f[0], 1)
		if id >= 1000 && id < 60000 && slices.Contains(strings.Split(field(group, "wheel", 3), ","), f[0]) &&
			hash != "" && hash[0] != '!' && hash[0] != '*' {
			return true
		}
	}
	return false
}

// account creates the administrator, unless cloud-init or an earlier run did.
func account() error {
	var files [3]string
	for i, name := range []string{"passwd", "shadow", "group"} {
		b, err := os.ReadFile("/etc/" + name)
		if err != nil {
			return err
		}
		files[i] = string(b)
	}
	if hasAdministrator(files[0], files[1], files[2]) {
		return nil
	}
	fmt.Println("\nCreate the administrator account.")
	var name, pass string
	var err error
	if err := ask("User name", "admin", func(a string) error {
		if !userName.MatchString(a) {
			return errors.New("use lower-case letters and digits")
		}
		if strings.HasPrefix(files[0], a+":") || strings.Contains(files[0], "\n"+a+":") {
			return errors.New("this name is already in use")
		}
		name = a
		return nil
	}); err != nil {
		return err
	}
	for {
		if pass, err = hidden("Password, at least 10 characters"); err != nil {
			return err
		}
		if len(pass) < 10 {
			fmt.Println("  Too short.")
			continue
		}
		again, err := hidden("Password again")
		if err != nil {
			return err
		}
		if again == pass {
			break
		}
		fmt.Println("  The passwords differ.")
	}
	if err := tool("", "useradd", "-m", "-G", "wheel", name); err != nil {
		return err
	}
	if err := tool(name+":"+pass, "chpasswd"); err != nil {
		tool("", "userdel", "-r", name)
		return err
	}
	admin = name
	return nil
}

// remote offers to log in over SSH. It comes last, because fetching a key needs
// the internet, and a router works well without it.
func remote() error {
	fmt.Print("\nLogging in from another computer with SSH is optional, and needs an SSH key.\n" +
		"You don't need it for the web interface, and can add it later: sudo thermo ssh-key\n\n" +
		"  github:NAME or codeberg:NAME   fetches your public keys from there\n" +
		"  ssh-ed25519 ...                a key that you paste\n" +
		"  only Enter                     no SSH\n\n")
	return ask("SSH key", "", func(a string) error {
		if a == "" {
			return nil
		}
		keys, err := chooseKeys(a, admin)
		if err != nil {
			return err
		}
		return addKeys(admin, keys)
	})
}
