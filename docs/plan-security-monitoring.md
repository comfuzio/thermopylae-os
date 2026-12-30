# Plan: blocking by country, more choices for Suricata, Zabbix, and files for phones

**Status: a plan for v0.2.1 and v0.2.2, with its [questions decided](#decided).** Of all this, [Countries](configuration.md#countries), Suricata's [kinds of traffic and exceptions](configuration.md#suricata), the files for devices and the [Zabbix agent](configuration.md#zabbix-agent) are built, not the key for ET Pro; showing the country with the alerts of CrowdSec and Suricata is still to come. What is marked as measured was measured on 24 December 2026 on the Intel N100 router with 8 GB. Facts about other projects come from their own pages on that day, unless marked otherwise.

| Part | What you get | Version |
|---|---|---|
| [Countries](#countries) | Choose from which countries your open ports can be reached, and which countries your networks cannot reach | v0.2.1 |
| [Suricata](#suricata) | Choices for torrents, Tor, games and chat; devices and networks that it leaves alone; your own ET Pro key | v0.2.1 |
| [Files for devices (TFTP)](#files-for-devices-tftp) | Upload a phone's firmware in the web interface, and the phone fetches it | v0.2.1 |
| [Zabbix agent](#zabbix) | Your Zabbix server watches the router | v0.2.1 |
| Zabbix proxy, Zabbix server | The router collects for a server elsewhere, or is the server | v0.2.2 |

## Countries

The router already refuses every connection from the internet that you did not open. So countries matter in two places.

**Coming in: who reaches what you opened.** For each port forward and each WireGuard server:

- *everyone* (as today),
- *only these countries*, or
- *everyone but these countries*.

"Only these" is the useful one: a camera or a game server for friends at home needs one or two countries, not a list of two hundred.

**Going out: what your networks cannot reach.** For each network, a list of countries. The answers to connections that others started are not affected; those are decided by "coming in".

Continents and "the EU" are shortcuts in the web interface that tick their countries. The configuration always stores the countries, so an update of the data never changes which ones you chose.

### What it cannot do

The page says this too, in short:

- **It is a filter, not a proof.** Anybody can rent a server or use a VPN in an allowed country. It cuts down noise; passwords and keys must be as good as before.
- **Where an address is and who runs it are different things.** Large services answer from many countries, and data about addresses is sometimes wrong. Blocking a country going out can break a website that has nothing to do with it.
- **It locks you out abroad.** If your WireGuard server only accepts Greece, you cannot get home from a hotel in Italy. The page says so when you choose it.
- **Certificates.** Whoever checks a name for a certificate over a port on the router may come from any country. The port that [NetBird's server](plan-netbird-server.md) needs for that must stay open to all, or its certificate cannot be renewed.

### How it works

- **A firewall table of its own**, as for CrowdSec's blocks. It can only refuse; "accept" there means "let the firewall decide". A mistake in the data can never open something.
- **Only new connections are looked up**, so connections that are up and the fast path cost nothing more. When you change the countries, connections that no longer fit are ended.
- **IPv4 and IPv6.** Today's address lists are IPv4 only, so they cannot be used for this as they are.
- **Never blocked:** your own networks, private addresses, the gateways of your providers, VPN servers given by address, and addresses you add. The router's own traffic, such as its updates, is not filtered.
- **An address in no country** is refused by "only these", and let through by the other two.
- **Lists you load are the ones you chose.** The kernel gets only the countries in use.
- **The 60 second undo** works as for every change.

Measured, with invented addresses, apart from the real firewall:

| Ranges in one set | Time to load | Memory less than before |
|---|---|---|
| 10,000 IPv4 | 0.04 s | 6 MB |
| 100,000 IPv4 | 0.4 s | 63 MB |
| 300,000 IPv4 | 1.2 s | 173 MB |
| 100,000 IPv6 | 0.4 s | 73 MB |

One run each, and the memory is the whole router's, so take it as a rough size. All countries together are 711,243 rows in DB-IP's file, so "everyone but Greece" is stored as Greece, turned around, and never as the rest of the world. What a lookup costs in speed is not measured yet.

### Where the countries come from

| Source | Licence | Needs | Updated |
|---|---|---|---|
| **DB-IP Lite** (proposed) | CC BY 4.0 | A credit with a link | Monthly |
| IPinfo Lite | CC BY-SA 4.0 | A credit, and an account for its token | Not stated |
| MaxMind GeoLite | Its own agreement | An account and a key, according to others | Not checked |

DB-IP Lite needs no account. It calls itself less complete and less exact than its paid data. Its page does not say whether IPv6 is included: that is the first thing to check, and without it the choice changes.

- A file with new data is used only if it can be read, contains the countries you chose, and has not shrunk or grown suspiciously. Otherwise the router keeps the last good one and says how old it is.
- The page shows the credit, and the date of the data.
- A router without the internet takes the file by hand, as for Suricata's rules.

### Seeing what it does

For each rule, how many connections it refused, and for the last ones the country, the address and the port. This also makes the alerts of CrowdSec and Suricata easier to read, as they can show the country as well. The list is kept in memory, and is gone after a restart.

A field "Which country is this address?" on the page answers most questions about why something does not work.

## Suricata

Before this plan there were two settings: `mode` (only tell, or also stop), and the numbers of rules to turn off. Of 39,805 rules on the N100, most are about malware.

### Kinds of traffic

For each kind: **off**, **tell**, or **stop**.

| Kind | Rules | Today | Proposed at first |
|---|---|---|---|
| Torrents and other file sharing between users | 80 (measured) | 73 tell; 7 are about malware and stop in IPS mode | Tell |
| Tor | Left out when unpacking | Off | Off |
| Games | Left out when unpacking | Off | Off |
| Chat | Left out when unpacking | Off | Off |

- **Stop needs IPS mode**, in which traffic waits for Suricata. In IDS mode the page offers to switch, and says that it is slower.
- **Malware rules stay as they are**, whichever kind they are filed under. Setting torrents to "off" does not turn off those seven.
- **Torrents are not caught for certain.** Many programs encrypt. Suricata sees typical signs, such as the search for other users, and the page must not promise more than that.
- A kind applies to all networks that Suricata watches. One choice per network would need one set of rules per network, and is left for later.

### Ads

Not in Suricata. Its rules named "adware" (682) are about unwanted *programs*, and they are in use already. It cannot take an ad out of a page that is encrypted, which is nearly all of them.

The router's DNS blocking does this: for each network, with lists for ads and trackers, and without looking into any traffic. The page for Suricata gets a line that says so and leads there.

### Devices and networks that it leaves alone

For a device that a rule keeps disturbing, or one that needs every bit of speed.

- **A device** is chosen from the list and stored by its hardware address (MAC). An IP address would not do: devices change their IPv6 addresses all the time. Phones that invent a new hardware address for a network must have that turned off.
- **A network** is left alone in its traffic with the internet. Its traffic with a network that is watched is still watched.
- **How:** in IPS mode the firewall does not hand these connections to Suricata, which also makes them faster. In IDS mode Suricata's filter leaves them out. Whether the filter by hardware address works on every kind of network (VLANs, bridges) must be tried.
- The page shows clearly who is not protected. The rest of the firewall, CrowdSec and the DNS blocking still apply to them.

### ET Pro, with your own key

ET Pro is the paid set of rules from the same maker, Proofpoint. Today the router deliberately leaves its rules out.

- **You type the key; the router checks it** by fetching the rules once, and says whether it was accepted.
- **The key is a secret** like all others: never shown again, and in no log or report. It is part of the download address, so error messages, which usually contain the address, must be cleaned first.
- **The expiry date.** We found no way to ask Proofpoint for it. So you may enter the date yourself, and the page shows "expires in 43 days". An alert comes 30 and 7 days before. If Proofpoint has a way, the router will use it instead.
- **If the key is refused,** the router says so, and goes on with the last good rules for 7 days. Then it changes to the free ET Open by itself. It is never without rules.
- **More rules need more memory.** With the free rules, Suricata uses about 510 MB (measured). ET Pro must be measured before we say which router it fits.
- We never pass ET Pro's rules on, not in images, tests or examples.

Testing this for real needs a valid key. Without one, we can only test against a server of our own that behaves like Proofpoint's.

### Snort instead of Suricata?

Proposed: **no**, only Suricata. Both do the same job, and the rules do not fit both ways:

| | Can it use the other's rules? |
|---|---|
| Suricata | Many of those written for Snort 2.9, whose language it grew out of, but not all: its documentation lists the differences. Not those for Snort 3 |
| Snort 3 | Not Suricata's. Emerging Threats' rules for Snort 2.9 can be converted, and Emerging Threats says that this does not make them good for Snort 3 |

- **Emerging Threats writes its rules for Suricata separately**, and we use those. Its public folder has rules for Snort 2.9, and none named for Snort 3.
- **Snort's own rules** come in three sets. *Community* is free. *Registered* is free, 30 days late, and "Integrators may not use this ruleset", so we could never include it; you would need an account of your own. *Subscriber* is paid.
- **The work would double:** Snort is not in Fedora, so we would build and update it ourselves, and the queue in the firewall, the alerts, the kinds, the exceptions and every test would be needed twice. The router could still run only one at a time.
- **What it would bring** is above all Cisco's own rules, for somebody who pays for them.

If that is worth it to enough people, it can become a package of its own later. Nothing in this plan stands in its way.

### Settings

```json
"suricata": {
  "mode": "ips",
  "kinds": {"torrents": "stop", "tor": "tell"},
  "except": {"devices": ["02:00:00:00:00:01"], "networks": ["guests"]},
  "pro": {"key": "...", "expires": "2027-12-01"}
}
```

## Files for devices (TFTP)

IP phones, switches and access points fetch their firmware and settings from a TFTP server. Example: flash Cisco IP phones.

**A page "Files for devices":** choose the network, drop the files in, turn it on. The router then does both halves:

1. **It serves the files,** read only.
2. **It tells the devices where.** Its DHCP server names the router in option 150 (addresses, which the standard prefers) and option 66 (a name or an address). Today our DHCP server can name neither, so this is new. If your files are on another server, you enter its address, and only the second half is used.

### Seeing why it does not work

This is the part that costs people hours. The page shows live who asks for what:

```
10.0.20.31  Cisco phone   SEP001122334455.cnf.xml   not there
10.0.20.31  Cisco phone   term41.default.loads      sent, 1 KB
```

So a missing file, a wrong name or a phone that never asks is seen at once. Names count exactly, also capital letters; if only those differ, the page says so. (The lines are an invented example.)

### Safety

TFTP has no password and no encryption, so:

- **Off by default,** and only for the networks you choose. Never from the internet, whatever the firewall rules say.
- **It turns itself off** after a time you choose: an hour (proposed), a day, or never. Phones that fetch their settings at every start need "never".
- **Read only.** No device can store or change a file. A device can only get what is in this one folder.
- **Settings of phones often contain passwords** for the telephone line. Everybody in that network can fetch them. The page says so when such a file is uploaded, and advises a network of their own for phones.
- **Uploads** need the administrator's login. At most 500 MB for a file and 2 GB together (proposed), so that they cannot fill the disk. A `.zip` can be unpacked, with the same limits.
- The files are not part of the backup. The page says that, too.

### What it is not

- **We supply no firmware.** It belongs to its maker; Cisco gives it to those who have an account and the right to it. You upload your own.
- **It does not know your phone.** Which files a model needs, and whether it needs a version in between, is in its maker's guide. A phone that loses power while it is flashed may be broken; the page warns about that.
- **Starting computers over the network (PXE)** needs one more DHCP setting for the name of the first file. It is small, and can come with this or later.

### How

The TFTP server is either Fedora's `tftp-server` (72 KB) or a small one of our own in Go. The live list of requests, including those that failed, decides which; the trial must show whether Fedora's says enough. It runs as a user of its own that can read this folder and nothing else.

```json
"tftp": {"networks": ["phones"]},
"networks": [{"name": "phones", "dhcp": {"start": "10.0.20.10", "end": "10.0.20.99", "tftp": "router"}}]
```

`dhcp.tftp` is `router` or the address of another server. That the server turns itself off is a state and not in the configuration.

## Zabbix

[Issue #37](https://github.com/comfuzio/thermopylae-os/issues/37) has the design for the agent and the proxy: the router's own values, remote commands off, encryption, ports open only for the named server, limited memory. It stays valid. This plan adds the server, and changes where the programs come from. Wazuh stays in the issue.

### Which version

Zabbix 8.0 LTS came out on 5 November 2026 and has full support until 30 November 2029. Fedora 45 has 7.4, whose full support ended on 12 November 2026. The rules are strict:

- **An agent** may be older than its server, but not newer.
- **A proxy** must have the same major version as its server. A 7.4 proxy still collects for an 8.0 server, but no longer gets changes, such as new items.

So one version from Fedora does not fit everyone:

| Part | Proposed | Why |
|---|---|---|
| Agent | 7.0 LTS, as a package that we build and sign, like Suricata | Fits servers with 7.0, 7.4 and 8.0. Limited support until 30 June 2029 |
| Proxy | Zabbix's own container image, in the version of your server | You choose 7.0 or 8.0; the router checks that they match |
| Server | Zabbix's own container images, 8.0 | Newest long support |

The agent stays a package, because in a container it would only see the container.

### Agent (v0.2.1)

One card: the address of your server, which networks may ask, and a key for the encryption, which the router makes and shows once. The router comes with a template for Zabbix, so that its values appear without work: connections up or down, delay and loss, VPNs, temperature, space, updates that wait, and a change that is not confirmed.

### Proxy (v0.2.2)

For somebody with a Zabbix server elsewhere: the router asks the devices at home and sends the results on, over one connection that it opens itself. If the line is down, it keeps them, up to a size you set. A container reaches no network by itself, so you choose which networks it may ask.

### Server (v0.2.2)

Three containers: server, database (PostgreSQL) and web page.

- **Memory.** Zabbix's example for a small installation, with 1,000 values, is 2 processors and 8 GB. That is the whole N100, and our containers together may use half of a router's memory. A home needs far fewer values, but whether it fits next to Suricata must be tried first. If not, the page will say what it needs, and not offer it below that.
- **The first login.** A new Zabbix server has a well-known name and password. The router replaces the password *before* the page can be reached by anybody.
- **Only from inside:** your networks and VPNs, never the internet.
- **The disk.** History is written all the time. We set how long it is kept (proposed: 14 days in detail, a year in hourly values), and a largest size, so that it can never fill the disk or wear out a small SSD.
- **Updates** need the safe way that the [plan for NetBird's server](plan-netbird-server.md#easy-updates) describes: copy, update, check, go back. A new major version changes the database and is never installed by itself.

**A weak point to know:** a Zabbix server on the router cannot tell you that the router is off, or that the internet is down. For that, something outside must watch. The page says so.

### Licence

Zabbix is AGPLv3 since version 7.0. The containers are Zabbix's own, unchanged, and we link to their source. The agent that we build comes with its source, like our other packages. We use no logo of theirs.

## Steps

Each is a pull request of its own. The one for TFTP depends on none of the others and can come first. They need what v0.2.0 brings (Suricata, DNS blocking, containers, alerts), so they start after its release.

**v0.2.1**

1. **Data about countries:** check DB-IP's file, IPv6 above all; read it, check it, update it; "which country is this address?".
2. **Countries in the firewall:** coming in and going out, and measure the speed with and without.
3. **Countries in the web interface,** with counters and the guide.
4. **Suricata: kinds of traffic,** and the line about ads.
5. **Suricata: devices and networks that it leaves alone.**
6. **Suricata: ET Pro.**
7. **Files for devices:** the server, the DHCP options, and the page with uploads and the live list. Tried with a real Cisco phone.
8. **Zabbix agent,** with the template.

**v0.2.2**

9. **Trial of the Zabbix server** on the N100: memory, processor, disk, next to Suricata. It decides whether step 11 is done at all.
10. **Zabbix proxy.**
11. **Zabbix server.** It needs the safe updates for containers from the plan for NetBird's server.

Tests in VMs, all with addresses and rules made for the test: an open port reached from an allowed country and refused from another, over IPv4 and IPv6; an unknown address; an existing connection ended when its country is taken away; your own networks never refused, even when the data says so; damaged, empty and shrunken data, each of which must keep the old one; no internet at the start; a torrent's signs told, stopped, and let through for a device that is left alone, in both modes; a malware rule that still stops with its kind off; the key in no log, report or error; a key refused, then the change to ET Open; a file fetched over TFTP from a chosen network, and refused from another and from the internet; a name that tries to leave the folder; storing a file refused; options 150 and 66 seen by a DHCP client; an upload that is too large, and a `.zip` that grows beyond the limit; an agent asked from the right server, from a wrong one and from the internet; remote commands refused; a proxy that keeps its values while the line is down.

## Decided

By the owner, on 24 December 2026:

| | Question | Answer |
|---|---|---|
| 1 | The name of blocking by country | "Countries" in the menu. **Pylae**, "the gates", as a name of its own, once it has been checked properly. Not Phalanx: that is the name of a known [Linux rootkit](https://www.theregister.com/2008/08/27/ssh_key_attacks_warning/) |
| 2 | Data about countries | DB-IP Lite, fetched by the router from DB-IP, if it includes IPv6. They then see the router's address once a month |
| 3 | ET Pro without a test key | Built against our own test server, and the page calls it untested, until somebody tries it with a valid key |
| 4 | The versions of Zabbix | Agent 7.0 LTS; proxy 7.0 or 8.0; server 8.0 |
| 5 | The Zabbix server on the router | Only if the trial shows that it fits |
| 6 | Snort | Not now; Suricata only. Looked at again on 27 December: Fedora 45 still has Suricata, and no Snort |
| 7 | TFTP | Tried with a real Cisco phone. That was done after the release of v0.2.1, on 30 December 2026, with two Cisco 6851 |
| 8 | What v0.2.1 contains | TFTP, countries and Suricata first, then the Zabbix agent, next to the map, users with rights, login in two steps and the down detector. NetBird's server moves to v0.2.2 |

## Sources

- [DB-IP Lite](https://db-ip.com/db/download/ip-to-country-lite), [IPinfo Lite](https://ipinfo.io/developers/ipinfo-lite-database)
- [What pfBlockerNG offers](https://docs.netgate.com/pfsense/en/latest/packages/pfblocker.html), the model for the wish. We use none of its code
- [The address of ET Pro's rules](https://community.emergingthreats.net/t/announcing-support-for-suricata-7-0-3/1735), shown there for Suricata 7; for Suricata 8 it must be checked
- Snort: [differences from Suricata](https://docs.suricata.io/en/latest/rules/differences-from-snort.html), [its three sets of rules](https://www.snort.org/faq/what-are-the-differences-in-the-rule-sets), [Emerging Threats on Snort 3](https://community.emergingthreats.net/t/snort3-snort2lua-and-the-emerging-threats-snort-2-9-ruleset/475), [its folder of rules](https://rules.emergingthreats.net/open/)
- TFTP: [DHCP option 150 (RFC 5859)](https://www.rfc-editor.org/rfc/rfc5859). A Cisco 6851 with multiplatform firmware asked for `6851-3PCC.xml` and `Cisco/CP-6851-3PCC/` with its hardware address and `.cfg`. Other models are known to us only from users' reports
- Zabbix: [which versions fit together](https://www.zabbix.com/documentation/8.0/en/manual/appendix/compatibility), [support](https://www.zabbix.com/life_cycle_and_release_policy), [requirements](https://www.zabbix.com/documentation/8.0/en/manual/installation/requirements), [containers](https://www.zabbix.com/documentation/8.0/en/manual/installation/containers)
