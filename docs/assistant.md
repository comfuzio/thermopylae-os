# The assistant

An optional AI model that explains the router and proposes changes. It is off until you turn it on, under Settings → Assistant, with a provider and your own key. You pay the provider directly.

| Provider | Data | API |
| --- | --- | --- |
| Mistral | stays in the EU | chat completions, `https://api.mistral.ai/v1` |
| Your own model (Ollama, LM Studio, llama.cpp, vLLM) | stays in your network | its OpenAI-compatible API, at the address you give, such as `http://192.168.1.20:11434/v1` |
| Anthropic (Claude) | may leave the EU | Messages API, `https://api.anthropic.com/v1/messages` |
| OpenAI | may leave the EU | chat completions, `https://api.openai.com/v1` |
| Google Gemini | may leave the EU | `generateContent`, `https://generativelanguage.googleapis.com/v1beta` |

"Show the models" asks the provider which models it offers, with your key.

## What leaves the router

Nothing, until you ask a question, look at the request, and press Send. The page shows the request exactly as it is sent: the address, the headers (the key appears as "(your key)") and every byte of the body. That request goes out once, and not after 15 minutes.

It holds the assistant's instructions, the [configuration reference](configuration.md), your question, and a summary of the router:

- the configuration, without passwords and keys (they are `hidden`, and the web interface's process never has them);
- placeholders such as `<hidden:wan1-address>` instead of your public addresses and gateways, PPPoE user names, MAC addresses, VPN endpoints, addresses and keys, your own Tailscale or NetBird server, your own DNS server such as a Pi-hole, and DNS servers other than DNS4EU;
- which connections and VPNs are up, the generation, the version;
- only if you tick the box: the names, addresses and networks of your devices, marked as untrusted, because devices name themselves.

## What comes back

Text, and at most one proposal: a whole configuration. The router refuses a proposal that sets a password, key or webhook of its own, or lets a new device into the WireGuard server with its own key, that spells a field name in any other way than the reference (such as `Management`) or has one twice, or that uses a placeholder anywhere but in its own place. It puts the placeholders back, and checks the proposal like any change. What you review is the configuration as the router read it, not the text the assistant wrote. A changed variable of a container is named, without its value. "Review this change" makes it your unsaved change; "Review and apply" shows every difference, and an applied change is undone after 60 seconds unless you confirm it. The assistant never applies anything.

## How it runs

`thermo-assistant` keeps the settings and keys in `/var/lib/thermopylae-assistant/settings.json` (mode 600, its own user), and is the only process that talks to the provider. A key for your own model is forgotten when you change its address, so that it never goes to another server. It runs without any capability, starts when the web interface asks, and ends a minute after the last question. Its log has the provider's host, the status and the size of each answer, never a question, an answer or a key.
