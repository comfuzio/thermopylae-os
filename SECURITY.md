# Security

## Report a hole

**Please don't open a public issue for it.** Use [the private form on GitHub](https://github.com/comfuzio/thermopylae-os/security/advisories/new). Only the maintainer and you can read it.

What helps: the version, what somebody needs in order to use the hole (an address on the internet, a device in the network, an account), and the steps. A rough report is better than none.

Please leave out your own passwords, keys and addresses. `thermo report` leaves out the ones it knows, but read what it wrote before you send it.

## What happens then

This is a small project with one maintainer, so these are goals and not a contract.

| | |
|---|---|
| First answer | within 7 days |
| Whether we can repeat it, and how bad it is | within 14 days |
| A new version for a serious hole | as soon as it is tested |
| Publication | together with the new version, or after 90 days at the latest, unless we agree on something else |

Each hole is published as an [advisory](https://github.com/comfuzio/thermopylae-os/security/advisories), and stands in the notes of the version that closes it. We name you if you want that. There is no reward in money.

## Which versions

A correction comes as a new version, which routers with an older one can install as an update. We don't change versions that are already out. How long a version is supported stands in the [README](README.md). Every version before 1.0 is early access and should not protect anything you depend on.

## What counts

- **The router:** a way in from the internet or from a network that should not have access, more rights than an account has, traffic that leaves by a path it is not meant for, a change that gets around the timed undo.
- **Updates and packages:** a router that takes a file which we did not sign, or an older one than it should.
- **The programs we include**, such as the kernel or Suricata: please tell their projects first. Tell us, too, if our settings make it worse or the correction is missing here.

Known and by design: whoever has an administrator's password, the router's disk, or the console of its virtual machine controls the router.

## Where to test

On a router of your own, best in a virtual machine: [how to run the tests](README.md#test). Please don't attack our website, our update server or other people's routers. If you keep to that and tell us first, we are glad about your work and won't take steps against you.

## What has been checked so far

The project's own tests attack the router in virtual machines, from the internet side and from inside. **No independent expert has reviewed it yet.** Most of the code was written with AI: see [how it is made](README.md#how-it-is-made).
