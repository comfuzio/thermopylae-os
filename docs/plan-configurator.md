# Plan: prepare the settings before the router exists

**Status: a plan, asked for by the owner on 31 December 2026. Nothing here is built, and the [questions](#questions) are open.**

The aim: set up a router in the browser, without a router. Keep the file in a repository of your own. Give it to a new router the first time it starts.

## What exists already

- **The settings file** (System → Settings file, or `thermo export`): the whole configuration with its passwords and keys, encrypted with your password (AES-256-GCM, the key by PBKDF2). `thermo import` and the web interface load it.
- **Strict checks:** the router refuses a setting that it does not know.
- **The interface with a pretend router**, for our tests. The live demo planned for v0.2.2 needs the same.

So saving the file for a repository works today. Missing are the configurator, the question at the first start, and a way to handle other network ports.

## The configurator

The real pages of the router, with nothing behind them. Choose how many ports, set up everything, and press **Save the file**.

- **The router's own checks run in it.** The Go code is compiled for the browser (WebAssembly), so both always agree. Tried on 31 December 2026 with today's code: it accepts our full test configuration and refuses an unknown setting with the router's own message. It adds 3.6 MB compressed. Two small changes were needed, because two files use calls that a browser does not have.
- **It sends nothing.** It is one HTML file that also works offline, and its content security policy forbids every connection.
- **It can open a file**, change it and save it again.

### One for each version

| Address | For |
|---|---|
| `/configurator/0.2.2/` | v0.2.2 |
| `/configurator/0.2.3/` | v0.2.3, and so on |
| `/configurator/` | the newest |

Each release builds its own from the same commit, with a checksum, and it never changes afterwards. The file says which version made it. The header has this field already.

| File from | Router | What happens |
|---|---|---|
| the same version | | loads |
| an older version | newer | loads. A test loads a file of every published version in every new one |
| a newer version | older | loads if it uses nothing new. Otherwise: "Made for 0.2.3, this router has 0.2.2. Update it, or use the configurator for 0.2.2" |

**v0.2.1 gets one only if it is worth the work:** that router can load the file after its setup, but never asks for it at the first start.

## The repository

Two things should stay apart: **our configurator, which is public, and your settings, which are private.**

- **A fork of a public repository on GitHub is always public.** So a fork is right for changing the configurator, and wrong for keeping settings.
- For settings we offer a **template** repository. "Use this template" makes a private one. It holds a folder for the file, a short guide, and a link to the configurator of each version.

**Yes, encrypted, and still private.** Whoever has the file can try passwords for as long as they like, and Git keeps every old version, also after you delete it or change the password. So the configurator:

- offers a password it made itself (six random words) instead of only asking for 10 characters;
- says clearly that the file belongs in a private repository, and what to do if it became public: change the passwords and keys in it, not only the password of the file;
- the readable part of the file shows the router's name, its version and the date. Nothing else.

**A readable file, as a second choice:** the same settings with `hidden` in place of every password and key. You can see in Git what changed, and share it when you ask for help. It still shows your networks, devices and addresses, and the page says so. The router asks for the missing passwords when it loads the file.

## At the first start

The setup on the console asks one more question, before the ports:

```
Do you have a settings file? (y/n) [n]
```

Enter goes on as today. With `y`:

1. **Where:** the router looks for `*.json` settings files on USB sticks, and on a second disk or CD image for virtual machines. It mounts them read-only, runs nothing from them, and lists what it finds: name, date, version.
2. **The password** of the file.
3. **Which port is which.** Ports are bound to their hardware address (MAC), and a new machine has others. If all are known, nothing is asked. Otherwise the setup shows each port with its cable state and asks: "Which one is wan1?"
4. **Missing passwords**, for a readable file.
5. **It applies and tries the internet.** The question "Keep these settings?" comes as today, and without an answer everything is undone.

The administrator is still made on the console. Accounts are not in the file, and neither are packages and their logins.

**Not over the network:** before the setup, the router has no address and no open port. That stays so.

**Not from the repository directly, for now:** it would need the internet before the router is set up, and a token for the private repository typed on a console.

## An update at the first start

Also asked for by the owner on 31 December 2026: whoever installs from an old ISO gets the newest version right away, if they want it. Once the settings are kept and the internet works, the setup looks for a newer version:

```
Version 0.2.4 is available. You have 0.2.2.
Install it now? The router restarts once. (y/n) [y]
```

- **Optional.** `n` changes nothing, and the update waits under Settings, Updates, as today.
- **The same update as today** (`thermo update install`): only with our signature, into the other slot, and the old version returns if the new one does not start.
- **No internet, or our server does not answer:** the setup says so and finishes. It never waits longer than 20 seconds for the answer.
- **The router says its version when it asks**, as in the daily question today, and nothing more.

**A settings file made for a newer version** needs the update first, but the update needs the internet. So the setup says "Made for 0.2.4, this router has 0.2.2", asks only for the internet connection, updates, restarts, and then asks for the file again.

**The limit:** only an ISO that already has this question can ask it. ISOs of v0.2.1 and older cannot. There, use Settings, Updates after the setup.

## Risks

- **A changed copy of the configurator can steal passwords.** Anybody may fork it. The guide says: use ours, or your own copy, and compare the checksum.
- **A file on a stick comes from outside.** It goes through the same strict reading as today, with the 4 MB limit, and the file system on the stick is read by the kernel: only FAT and ISO 9660, only after you said `y`.
- **An ISO that is very old** may not know our newest signing keys, or may be too far behind for a direct update. The test below shows from which version on it works, and the setup must say plainly when it does not.
- **WireGuard keys:** two routers with the same file have the same keys. The setup says so when the file comes from another machine, and offers new ones.

## Steps

| Step | What | Size |
|---|---|---|
| 1 | Files without MAC addresses, and the question which port is which, also for `thermo import` | medium |
| 2 | The question at the first start, with USB stick and second disk | medium |
| 3 | The clear message for a file of a newer version, and the test with old files | small |
| 4 | The update at the first start | small |
| 5 | A file made for a newer version: update first, then ask again | medium |
| 6 | The readable file without passwords | medium |
| 7 | The live demo, which is the base of the next step | planned already |
| 8 | The configurator, one for each version | large |
| 9 | The template repository and the guide | small |

Steps 1 to 5 are useful alone: a reinstall, or a new machine, with the file you can save today.

**Tests in VMs:** the first start with a file on a stick and on a CD image; other MAC addresses; a wrong password; a damaged file; a stick pulled out halfway; a newer file; no internet, and everything undone. For the update: from every published version that has the question to the newest, with `n`, without internet, and with a new version that does not start.

**To check first:** the image has the kernel modules for FAT and ISO 9660, but nobody has tried a USB stick in the setup of an installed router.

## Questions

1. **Steps 1 to 4 in v0.2.2, and the configurator in the version after?** Recommended: yes. v0.2.2 is already large.
2. **A template for private settings, instead of a fork?** Recommended: yes, for the reason above.
3. **Encrypted as the default, and readable as a choice?** Recommended: yes.
4. **A configurator for v0.2.1?** Recommended: no. Start with the first version that asks for the file.
5. **Is "yes" the default for the update?** Recommended: yes. A new router should not start with known problems, and nobody depends on it yet.
