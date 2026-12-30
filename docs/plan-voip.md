# Plan: networks by purpose, and one for IP phones

**Status: a plan for v0.2.2, asked for by the owner on 30 December 2026. Nothing here is built, and the [questions](#questions) are open.** It comes from a day with three real Cisco 6851 phones, a router with v0.2.1 and a FreePBX server.

The aim: plug in a phone, new or wiped, and it finds its telephone system, its settings and the right time **by itself**.

## What we saw

- **The phone says what it wants.** When it asked for an address, the 6851 also asked for the options 42, 66, 150, 159 and 160, among others.
- **A wiped phone came back by itself** in a network whose DHCP server (not ours) gave it the address of the settings, in the form `http://ADDRESS:PORT/`. It fetched its files over HTTP from the FreePBX server, and was registered 40 seconds later.
- **Our own server gives 66 and 150 only**, and only for TFTP, without a port. So this way is not possible with our router today.
- **Without a time server the date was wrong** by seven weeks, until the phone got one. Encrypted connections can fail then.
- **A wrong VLAN is the worst mistake.** One phone kept the VLAN of its last network and got no address here. Another was told a VLAN in its settings file although its port was untagged, and could not even fetch the corrected file. It had to be wiped again.

## What you get

**Networks → Add → For IP phones** asks for a name, a VLAN if you use one, and **where the phones find their settings**:

| Choice | What you enter |
|---|---|
| The telephone system has them | Its address, such as `http://10.0.30.5:8084/` or `tftp://10.0.30.5` |
| This router has them | Nothing. It uses [Files for devices](configuration.md#files-for-devices) |
| Nowhere, I set up each phone by hand | Nothing |

The rest is filled in, and you can change it:

- **Addresses** for the phones by DHCP, and the time server.
- **Kept apart:** the phones reach their telephone system and the time server. They reach the internet only if you say so, for a telephone service outside. Other networks cannot reach the phones' web pages, except from the ones you choose.
- **Calls first** when the line is full, with the priority "Game, Normal, Background" that is planned for v0.2.2 too. Phones get a level of their own above them.
- **What happened to each phone:** the page shows for each phone whether it got an address, was given the settings' address, and, with *This router has them*, which file it asked for and whether it was there.
- **"This phone sends in VLAN 2000, which this port does not have."** The router sees that today and says nothing. This message would have saved us an hour.

## The options

| Option | Content | Who uses it |
|---|---|---|
| 160 | The whole address as text, `http://10.0.30.5:8084/` | Cisco with multiplatform firmware, Polycom |
| 159 | The same | Cisco with multiplatform firmware |
| 66 | A name, an address, or the whole address as text | Most makers. Old phones understand a plain name or address only |
| 150 | One or more IPv4 addresses. **No port and no `http`** | Cisco |
| 42 | IPv4 addresses of time servers | Most |

Only the row of the 6851 was seen by us. The others come from the makers' documents, and each has to be checked before we name it in the interface.

What the router sends follows from the one address you enter:

- `tftp://` without a port: 66 and 150 as today, and 160 with the whole address.
- `http://`, `https://`, or a port: 160, 159 and 66 with the whole address, and **no 150**, because it would send phones to a TFTP server that does not exist.

In the configuration, the field `tftp` of a network's `dhcp` stays as it is. A new one takes the whole address, and only one of the two can be set:

```json
{"name": "phones", "vlan": 30, "address": "10.0.30.1/24",
 "dhcp": {"start": "10.0.30.100", "end": "10.0.30.200",
          "provisioning": "http://10.0.30.5:8084/", "ntp": ["10.0.30.5"]}}
```

**Other options** for devices we don't know: a list with a number and a text or addresses, under *More settings* of every network. Numbers that the router needs itself, such as the address, the gateway and DNS, are refused.

## The VLAN

- **Untagged is the simple way.** A port that belongs to the phone network alone needs nothing on the phone, also after a wipe. The page suggests this.
- **A PC behind the phone** needs a tagged VLAN for the calls. A wiped phone does not know its number. The network can tell it with LLDP-MED, but only the box that the phone is plugged into can do that: our router if it is one of its ports, otherwise your switch.
- We send no VLAN in a settings file, and the page warns about it, for the reason above.

## Safety

- **Settings files often hold the password of the telephone line,** and TFTP and `http` send them readable. That is acceptable only in a network with nothing but phones, so this one is kept apart from the start.
- Whoever answers DHCP decides where phones get their settings. A foreign DHCP server in the phone network could take them over. The router should notice one and warn.
- The router stores no passwords of telephone lines and does not make the settings files. The telephone system knows them, and keeps them.

## Networks by purpose

IP phones are one case of something larger. Today every new network starts empty, and you have to know which rules it needs. Instead, **Networks → Add** asks what it is for:

| Purpose | What it fills in | What it asks you |
|---|---|---|
| **Home or office** | Reaches the internet and the router's page | – |
| **Guests** | Internet only. No other network, not the router's page, and guests cannot reach each other where the router can prevent it | A VPN with kill switch? |
| **IP phones** | [As above](#what-you-get) | Where the settings are |
| **Smart home** | Internet yes, your networks no. Your own network may start connections to it | Which device controls it, such as Home Assistant |
| **Cameras** | **No internet.** They reach the recorder and the time server only | The recorder's address |
| **Servers** | Reached from outside only by the port forwards you make. Cannot start connections to your other networks | Which ones to publish |
| **Games** | Your priority "Game", and the [page for gaming](plan-gaming.md) knows its devices | – |
| **Children** | The DNS list for adults' content, and hours without internet | Which hours |
| **Switches and access points** | The address of their [controller](configuration.md#controllers) | Which controller |
| **Empty** | Nothing, as today | – |

- **A preset is only a start.** It writes ordinary networks, rules and routes, which you see before you apply them and can change later. The router does not remember that it was a preset, so nothing changes behind your back in a later version.
- **It explains itself.** Each rule that it makes has a name that says why it is there.
- **Your own presets:** save a network of yours as one, without addresses and names of devices, and load it on another router. This is for people who set up the same thing at many places.
- *Children* needs hours for a network, and *Guests* needs devices in one network kept apart. The router has neither today. On Wi-Fi, only the access point can keep guests apart, and the page says so.
- We begin with **Guests, IP phones, Smart home and Cameras**. They need little that is not there, and are what most people make a second network for.

## Steps

| Step | What | Size |
|---|---|---|
| 1 | The settings' address and time servers in DHCP (160, 159, 66, 42), and other options | small |
| 2 | *For IP phones* under Networks, kept apart, and the state of each phone | medium |
| 3 | The message about a VLAN that the port does not have | small |
| 4 | LLDP-MED on the router's own ports | medium |
| 5 | Calls first, together with the priorities for devices | with those |
| 6 | The question about the purpose, with Guests, Smart home and Cameras | medium |
| 7 | The other purposes, and your own presets | later |

**Tests:** a VM asks for the options as the 6851 did, and must get exactly these. Then a real phone is wiped at the router and must register at a real FreePBX, untagged and, for step 4, tagged.

## Questions

Each has the answer that we suggest.

1. **Is the router a time server for its networks?** It is none today. Suggested: yes, for the networks you choose, so that phones and cameras need no internet for the time.
2. **May phones reach the internet?** Suggested: no, unless you turn it on for a service outside.
3. **Free options for every network,** not only for phones? Suggested: yes, under *More settings*.
4. **LLDP-MED in v0.2.2?** Suggested: only if there is time. Untagged ports work without it.
5. **Makers by name,** such as "Yealink" or "Cisco", in the interface? Suggested: only those tried with a real phone.
6. **Which purposes first?** Suggested: Guests, IP phones, Smart home and Cameras. The others follow when somebody asks for them.
7. **May cameras reach the internet?** Suggested: no. Many send pictures or data to their maker. Whoever needs the maker's app turns it on.
