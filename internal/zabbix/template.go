package zabbix

// The template for a Zabbix server: which values to ask for, and when to raise
// a problem. Made here, so that it always fits what the router reports.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

type m = map[string]any

// uuid is always the same for the same thing, so that a newer template
// replaces the older one and keeps its history.
func uuid(name string) string {
	h := sha256.Sum256([]byte("thermopylae-os zabbix " + name))
	h[6], h[8] = h[6]&0x0f|0x40, h[8]&0x3f|0x80 // a UUID of version 4, as Zabbix asks for
	return hex.EncodeToString(h[:16])
}

// Template is for import into Zabbix 7.0 or newer. active: the agent sends by
// itself; otherwise the server asks.
func Template(active bool) []byte {
	id, name := "thermopylae-os", "thermopylae-os router"
	if active {
		id, name = "thermopylae-os active", "thermopylae-os router, agent sends"
	}
	const report = "vfs.file.contents[" + ReportFile + "]"
	u := func(what string) string { return uuid(id + " " + what) }
	path := func(p string) m { return m{"type": "JSONPATH", "parameters": []string{p}} }
	// A value that can be missing, such as the temperature of a virtual machine.
	maybe := func(p string) m {
		return m{"type": "JSONPATH", "parameters": []string{p}, "error_handler": "DISCARD_VALUE"}
	}
	trigger := func(name, expression, priority, about string) m {
		return m{"uuid": u("trigger " + name), "expression": expression, "name": name, "priority": priority, "description": about}
	}
	at := func(f, key, rest string) string { return f + "(/" + id + "/" + key + rest + ")" }
	// item: kind is Zabbix's type of value.
	item := func(name, key, kind, units string, more m) m {
		x := m{"uuid": u("item " + key), "name": name, "key": key, "value_type": kind}
		if active {
			x["type"] = "ZABBIX_ACTIVE"
		}
		if units != "" {
			x["units"] = units
		}
		if kind == "CHAR" || kind == "TEXT" {
			x["trends"] = "0"
		}
		for k, v := range more {
			x[k] = v
		}
		return x
	}
	// part: a value out of the report.
	part := func(name, key, kind, units string, how []m, more m) m {
		x := item(name, key, kind, units, m{"type": "DEPENDENT", "delay": "0", "master_item": m{"key": report}, "preprocessing": how})
		for k, v := range more {
			x[k] = v
		}
		return x
	}
	upDown, state := m{"valuemap": m{"name": "Up or down"}}, m{"valuemap": m{"name": "Service"}}

	items := []m{
		item("Report of the router", report, "TEXT", "", m{"history": "0", "description": "All of the router's own values at once. The others are taken out of it."}),
		item("Agent answers", "agent.ping", "UNSIGNED", "", m{"triggers": []m{
			trigger("The router does not answer", at("nodata", "agent.ping", ",5m")+"=1", "HIGH", "It is off, or the way to it is down.")}}),
		item("Uptime", "system.uptime", "UNSIGNED", "uptime", nil),
		item("Processor", "system.cpu.util", "FLOAT", "%", nil),
		item("Memory available", "vm.memory.size[pavailable]", "FLOAT", "%", m{"triggers": []m{
			trigger("Little memory left", at("max", "vm.memory.size[pavailable]", ",10m")+"<5", "WARNING", "")}}),
		part("Version", "thermo.version", "CHAR", "", []m{path("$.version")}, nil),
		part("Update that waits", "thermo.update", "CHAR", "", []m{path("$.update")}, m{"triggers": []m{
			trigger("An update waits: {ITEM.LASTVALUE1}", at("length(last", "thermo.update", ")")+">0", "INFO", "Install it in the router's web interface under Updates, or restart the router if it is installed already.")}}),
		part("Change not confirmed yet", "thermo.unconfirmed", "UNSIGNED", "", []m{path("$.unconfirmed")}, m{"valuemap": m{"name": "Yes or no"}}),
		part("Number of the configuration", "thermo.generation", "UNSIGNED", "", []m{path("$.generation")}, m{"triggers": []m{
			trigger("The configuration was changed", at("change", "thermo.generation", "")+"<>0", "INFO", "Who and what: see History in the router's web interface.")}}),
		part("Time of the report", "thermo.time", "UNSIGNED", "unixtime", []m{path("$.time")}, m{"triggers": []m{
			trigger("The router's own values are old", at("fuzzytime", "thermo.time", ",10m")+"=0", "AVERAGE", "The agent answers, but the part of the router that measures does not, or the two clocks differ.")}}),
		part("Temperature", "thermo.temperature", "FLOAT", "°C", []m{maybe("$.temperature")}, m{"triggers": []m{
			trigger("The processor is hot", at("min", "thermo.temperature", ",5m")+">{$THERMO.HOT}", "WARNING", "Look at the fan, and at the air around the router.")}}),
		part("Space free", "thermo.space.free", "UNSIGNED", "B", []m{maybe("$.space.free")}, nil),
		part("Space free, in percent", "thermo.space.pfree", "FLOAT", "%", []m{maybe("$.space"),
			{"type": "JAVASCRIPT", "parameters": []string{"var s = JSON.parse(value); return s.total ? 100 * s.free / s.total : 100"}}}, m{"triggers": []m{
			trigger("Little space left", at("last", "thermo.space.pfree", "")+"<{$THERMO.SPACE}", "WARNING", "")}}),
	}

	// find makes the parts of one list in the report into items.
	find := func(what, list string, prototypes func(of func(string) []m) []m) m {
		of := func(field string) []m {
			return []m{maybe("$." + list + "[?(@.name=='{#NAME}')]." + field + ".first()")}
		}
		return m{"uuid": u("rule " + list), "name": what, "key": "thermo." + list, "type": "DEPENDENT", "delay": "0", "master_item": m{"key": report},
			"preprocessing": []m{path("$." + list)}, "lld_macro_paths": []m{{"lld_macro": "{#NAME}", "path": "$.name"}}, "item_prototypes": prototypes(of)}
	}
	ways := func(what, key, down, priority string) func(of func(string) []m) []m {
		return func(of func(string) []m) []m {
			up, loss := "thermo."+key+".up[{#NAME}]", "thermo."+key+".loss[{#NAME}]"
			return []m{
				part(what+" {#NAME}", up, "UNSIGNED", "", of("up"), m{"valuemap": upDown["valuemap"], "trigger_prototypes": []m{trigger(down, at("max", up, ",2m")+"=0", priority, "")}}),
				part(what+" {#NAME}: delay", "thermo."+key+".delay[{#NAME}]", "FLOAT", "!ms", of("delay_ms"), nil),
				part(what+" {#NAME}: lost packets", loss, "FLOAT", "%", of("loss_percent"), m{"trigger_prototypes": []m{trigger(what+" {#NAME} loses packets", at("min", loss, ",10m")+">{$THERMO.LOSS}", "WARNING", "")}}),
			}
		}
	}
	bits := []m{{"type": "CHANGE_PER_SECOND", "parameters": []string{""}}, {"type": "MULTIPLIER", "parameters": []string{"8"}}}
	rules := []m{
		find("Internet connections", "wans", ways("Internet connection", "wan", "Internet connection {#NAME} is down", "HIGH")),
		find("VPNs to elsewhere", "vpns", ways("VPN", "vpn", "VPN {#NAME} is down", "AVERAGE")),
		find("Ports", "ports", func(of func(string) []m) []m {
			return []m{
				part("Port {#NAME}", "thermo.port.up[{#NAME}]", "UNSIGNED", "", of("up"), upDown),
				part("Port {#NAME}: speed", "thermo.port.speed[{#NAME}]", "UNSIGNED", "!Mbit/s", of("speed_mbit"), nil),
				item("Port {#NAME}: received", "net.if.in[{#NAME}]", "UNSIGNED", "bps", m{"preprocessing": bits}),
				item("Port {#NAME}: sent", "net.if.out[{#NAME}]", "UNSIGNED", "bps", m{"preprocessing": bits}),
			}
		}),
		find("Services", "services", func(of func(string) []m) []m {
			key := "thermo.service[{#NAME}]"
			return []m{part("Service {#NAME}", key, "UNSIGNED", "", of("state"), m{"valuemap": state["valuemap"],
				"trigger_prototypes": []m{trigger("Service {#NAME} failed", at("min", key, ",3m")+"=2", "AVERAGE", "")}})}
		}),
	}
	group := m{"uuid": uuid("group"), "name": "Templates/thermopylae-os"}
	values := func(name string, pairs ...string) m {
		var l []m
		for i := 0; i < len(pairs); i += 2 {
			l = append(l, m{"value": pairs[i], "newvalue": pairs[i+1]})
		}
		return m{"uuid": u("values " + name), "name": name, "mappings": l}
	}
	out, _ := json.MarshalIndent(m{"zabbix_export": m{"version": "7.0", "template_groups": []m{group}, "templates": []m{{
		"uuid": u("template"), "template": id, "name": name, "groups": []m{{"name": group["name"]}},
		"description": "Values of a router with thermopylae-os. Give the host the encryption \"PSK\", with the name and the key that the router shows.",
		"items":       items, "discovery_rules": rules,
		"macros":    []m{{"macro": "{$THERMO.HOT}", "value": "90", "description": "Degrees Celsius"}, {"macro": "{$THERMO.LOSS}", "value": "20", "description": "Lost packets, in percent"}, {"macro": "{$THERMO.SPACE}", "value": "10", "description": "Free space, in percent"}},
		"valuemaps": []m{values("Service", "0", "Stopped by hand", "1", "Runs", "2", "Failed"), values("Up or down", "0", "Down", "1", "Up"), values("Yes or no", "0", "No", "1", "Yes")},
	}}}}, "", "  ")
	return append(out, '\n')
}
