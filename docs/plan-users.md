# Plan: users with rights, two-factor sign-in, and a log of who did what

**Status: a plan for v0.2.2, with [questions for the owner](#questions-for-the-owner). Nothing here is built.** What it says about today was read in the code on 24 and 28 December 2026.

| Part | What you get |
|---|---|
| [Roles](#roles) | Give someone an account that can look, or do daily things, without being able to change the router |
| [Two-factor sign-in](#two-factor-sign-in) | A code from your phone in addition to the password |
| [The log](#the-log) | Who signed in, who changed what, and who was connected by VPN, for as long as you choose |
| [Getting back in](#getting-back-in) | What to do when the phone or the password is lost |
| [Console and SSH](#console-and-ssh) | What changes there: little, on purpose |

## How it is today

- Accounts are normal Linux accounts, kept in `/etc`. The setup creates the first one.
- There is one kind of user for the web interface: members of the group `wheel`, who may do everything. `root` can never sign in there.
- The group `thermo-view` exists, but only for `thermo status` on the command line.
- A small program checks each password. systemd starts it for that one check, and the web server itself cannot read the password file.
- The web terminal is off at first, and asks for the password every time.
- SSH takes keys only, never a password.
- Everyone who is signed in can call every request of the [API](api.md). Sessions know the user's name, but only the web terminal uses it.
- The history of configuration changes says when, from which to which, and how it ended, but not who. It is never shortened, while only the last 50 configurations are kept.
- Sign-ins are in the system's journal, with the address and without the name. The journal drops its oldest entries by size, not by age.
- Nobody records who was connected by VPN. The router only knows when each WireGuard device was last heard.

## Roles

Three roles. More can come later; fewer mistakes happen with three that people understand.

| | Viewer | Operator | Administrator |
|---|---|---|---|
| Dashboard, devices, traffic, ping, alerts, history | yes | yes | yes |
| Configuration, with keys and passwords hidden | yes | yes | yes |
| Get alerts in their own browser | yes | yes | yes |
| Their own password and second factor | yes | yes | yes |
| Pause DNS blocking, for at most 24 hours as today | – | yes | yes |
| Block and unblock an address (CrowdSec) | – | yes | yes |
| Ping, traceroute and the other tools | – | yes | yes |
| Restart a container, read its log | – | yes | yes |
| Restart a service, such as DNS | – | yes | yes |
| Turn on the speed test server for a while | – | yes | yes |
| The emergency button, on and off | – | yes | yes |
| Look for updates of the router and its packages | – | yes | yes |
| Send a test alert | – | yes | yes |
| Change the configuration, confirm or undo a change | – | – | yes |
| Install updates, restart the router | – | – | yes |
| Packages: download, delete data, sign in to Tailscale and NetBird, CrowdSec's console | – | – | yes |
| Update a container, stop a service | – | – | yes |
| Disks, files for devices, the game cache's downloads | – | – | yes |
| Record traffic, download recordings | – | – | yes |
| Files with secrets: a WireGuard device's file, the settings file, the problem report | – | – | yes |
| The assistant, the cloud link | – | – | yes |
| Users, the web terminal | – | – | yes |
| [The log](#the-log) of everybody | – | – | yes |
| Their own sign-ins | yes | yes | yes |

Why the lines are there:

- **Changing the configuration is one right, not many.** Someone who may edit the firewall can open the router to everybody, so "firewall only" would promise more safety than it gives.
- **Recordings show what people do**, so only an administrator gets them.
- **The emergency button** is for whoever is there when it happens. At the router's own screen, F9 needs no account at all.
- **Stopping a service** can switch off protection, such as Suricata, so it is not the same right as restarting one.
- **A viewer sees a lot, too**: which devices are at home, when, and how much they use. The page says so when you create one.
- **The assistant** sends facts about the router to an outside service, on the owner's account.

### How it is enforced

- **One table in the API**, with the smallest role for each request. A request that is missing in the table is refused for everybody but administrators, and a test fails if a request has no entry. So a new request cannot be forgotten.
- **The password check answers with the role.** The web server never decides it.
- **The role is read again** while a session is open. Taking a role away, or deleting the user, ends that user's sessions, terminals and recordings at once.
- **The interface hides** what the role may not do. That is for clarity only; the API decides.
- **The history says who**, and so does [the log](#the-log). Today it names nobody.

**The limit, as today:** all requests pass through the web server. Someone who takes over that process can do what the web server may ask for, whatever the role. Roles protect against people with an account, not against that. Passing a proof of the user on to the other services would help, but only a little, because the process also sees passwords while they are typed.

### Where users are kept

As Linux accounts, as today, with the groups `thermo-view` and `thermo-operate` (new) beside `wheel`. **Not in the configuration.** Reasons:

- Going back to an older configuration must not bring back a user you removed, or an old password.
- The configuration can be shown and saved in the history. Password hashes don't belong there.

What follows from that:

- **The timed undo does not cover users.** So other rules protect you: the last administrator cannot be deleted or lose the role, you cannot take your own role away, and nothing about users changes while a configuration change waits to be confirmed. The timed undo of the configuration stays as it is.
- **The settings file has no users**, as today. On a new router the setup asks for the first administrator again.
- **Viewers and operators get no shell**, neither on the console nor over SSH, unless an administrator allows it on the command line.
- **After going back to an older version of the router**, that version knows only administrators. Viewers and operators cannot sign in there, which is the safe side.

## Two-factor sign-in

**Codes from an app** (TOTP, [RFC 6238](https://www.rfc-editor.org/info/rfc6238/)): six digits, new every 30 seconds. Any common app works, no account or internet is needed, and nothing is sent anywhere.

**Why not passkeys first.** They would be better, because a false website cannot use them. But browsers tie a passkey to a name, and refuse it for an address such as `https://192.168.10.1`. Our certificate is made by the router, which the browser does not trust either. Passkeys need a name with a real certificate first, so they are a later step.

### How it works

1. Under your own account, choose "Two-factor sign-in", enter your password, and scan the picture. It is drawn on the router.
2. Enter a code. Only then is it on, so a wrong scan cannot lock you out.
3. The router shows ten recovery codes, once. You confirm that you saved them.

Signing in then has two steps: name and password, then the code. The details:

- **The code is only asked for after the right password**, and there is no session before both are right.
- **Guessing:** wrong codes count like wrong passwords, with the same waiting time. In addition they count for each user, so that many addresses together cannot guess. That second limit slows down only people who already have the password, so strangers cannot use it to lock you out.
- **Each code works once.** The router remembers the last one it took.
- **The clock:** the code before and the code after count too. If the router's own clock is not set yet, for example after a power cut without internet, the page says so and asks for a recovery code.
- **Where the secret is:** in a file of its own that only the checking program can read, like the password file. It has to be readable there, so a stolen disk gives it away. Recovery codes are stored as hashes.
- **The web terminal** asks for password and code each time. Turning two-factor sign-in off, new recovery codes, and creating users ask for them, too.
- **An alert** goes out when it is turned on or off, when a recovery code is used, and when a user is added or gets another role.
- **Optional for everybody.** An administrator can require it for a role. Whoever has none yet sets it up at the next sign-in. You can only require it for administrators once you have it yourself.

**After going back to an older version of the router**, that version does not know the second factor, and the password alone is enough. The page and the notes for the version must say so.

## The log

A page "Activity", for administrators: a list that can be searched and filtered by person, kind and time, and saved as a file.

### What is in it

| Kind | What is written |
|---|---|
| Sign-ins | Who, from which address, when, and until when. Wrong passwords, too, and how often |
| Changes of the configuration | Who, when, which parts, and the outcome: confirmed, undone by hand, undone by the timer. A click shows the difference, with keys and passwords hidden, for as long as that configuration is kept |
| Actions | Updates, packages, restarts, services, the emergency button, blocked addresses, containers |
| Sensitive things | A terminal was opened, traffic was recorded, a file with secrets was downloaded, a user or a role was changed, two-factor sign-in was turned on or off |
| VPN connections | Which device of which WireGuard server on this router, from which address, from when to when |
| The router itself | Starts, and updates that went back by themselves |

**What is never in it:** passwords, keys and codes, what somebody types in a terminal, and **which websites or servers the devices in your networks talk to**. The statistics count how much a device uses, and never with whom it talks. The log keeps to that.

### It is open, not hidden

- **Everybody with an account is told** that there is a log and for how long it is kept: on the sign-in page, and in full under their own account, where they also see their own sign-ins.
- **The page of a WireGuard server says it, too**, next to the file for a new device, so that you can pass it on.
- **There is no hidden mode**, and no setting that keeps the log for ever. It holds names, addresses and times of people. In the EU such data needs a purpose, an end and an answer to "what do you know about me?". A log that nobody knows of would be a risk for the company that runs the router, not a protection.

This is a design that should make it easy to follow the rules, not legal advice. Whoever uses the router at work still has to tell the people there.

### How long

- **90 days**, or 7 to 365 as you choose. Older entries are deleted every day.
- **At most 50 MB.** If that is not enough, the oldest days go first, and the page says that the log is shorter than you wanted.
- **VPN connections have a switch of their own.** Some want to know who changed the router, but not when a relative was connected.
- **The history of configuration changes gets the same end.** Today it has none.

### Can somebody change it?

- **In the web interface nobody can change or delete a single entry**, not even an administrator. An administrator can clear the whole log. That starts a new one, whose first entry says who did it and when, and it sends an alert.
- **Undoing a change never removes an entry**, because the log is not part of the configuration.
- **An administrator with a shell can change the file**, as with every program on a machine that is theirs. We say so instead of promising a log that cannot be changed.
- **A copy on another machine** is the answer to that:

### A copy for your log server

Companies collect the logs of all their devices in one place. The router can send each entry there as it happens, in the usual format (syslog, [RFC 5424](https://www.rfc-editor.org/info/rfc5424/)).

- **With TLS** ([RFC 5425](https://www.rfc-editor.org/info/rfc5425/)) and the certificate you name, or plain TCP. The page warns that plain TCP can be read on the way, and belongs in your own network or a VPN only.
- **No UDP at first**: it loses entries without a word.
- **If the server is away**, the router keeps the entries and sends them later, from the log it has anyway. An alert goes out after an hour.
- **Off at first.** Nothing leaves the router by itself, and nothing goes to our cloud.
- What was sent is kept there for as long as that server decides. The page says so.

### How it works inside

- **One service writes the file.** The others tell it what they did. It lies under `/var/lib/thermopylae`, one file for each day, readable by root only. An update keeps it.
- **The service that does a thing reports it**, and not the web page that asked for it. So a change made on the command line is there, too. The name comes from the sign-in, or from `sudo` on the command line. A shell of root itself is written as `root`.
- **The name of the person comes through the web server**, with the limit that is described under [roles](#how-it-is-enforced): someone who takes over that process could use another name.
- **A wrong password** is written with the name only if an account with that name exists. Otherwise it says "unknown name", because people type their password into the wrong field.
- **Nobody can fill the disk with it.** Wrong passwords from one address are counted in one entry for each hour.
- **If an entry cannot be written**, for example because the disk is full, the change is made all the same and an alert goes out. A router that refuses its owner because of a log would be worse.
- **The clock:** entries from before the router knows the time are marked, and keep their order.
- **WireGuard has no sign-in and no sign-out.** A device in use makes a new handshake every two minutes or so. The router takes the first one as the start, and the last one as the end once there has been none for five minutes. So times are exact to a few minutes, and the page says "about". A phone that sleeps shows as several connections, and those with less than 15 minutes between them become one.
- **Tailscale and NetBird** keep such lists on their own servers. The router does not copy them.
- **The problem report does not contain the log**, and neither does the settings file.

After going back to an older version of the router, the log stays where it is and gets no new entries until you are back. It then shows the gap.

## Getting back in

| What is lost | The way back |
|---|---|
| The phone | One of the ten recovery codes. Each works once; then set up the new phone |
| The phone and the recovery codes | Another administrator turns it off for you, and you set it up again |
| The same, and there is no other administrator | On the console, or over SSH with your key: `sudo thermo user two-factor off NAME` |
| The password | Another administrator sets a new one: `sudo passwd NAME` |
| The password, and there is no other administrator | Today: install again and load your settings file. An SSH key does not help, because `sudo` asks for the password. See question 5 |

There is no way back by mail or through us, and the cloud can never turn it off. Whoever could do that could also get in.

**The setup and the page say this before you turn it on**, and suggest a second administrator, and keeping the recovery codes away from the phone.

## Console and SSH

**Console: password only.** Whoever stands at the router, or has its screen in Proxmox, can switch it off or replace its disk anyway. And it is the way back in when the phone is lost, so it must not need the phone. In Proxmox this means: who can open the console of the virtual machine has the last word, so protect Proxmox with a second factor, too.

**SSH: keys only, as today.** A code would add little, and programs that sign in by themselves would stop working. If you want a second factor there, use a key that lives on a security key (`sk-ssh-ed25519`); `thermo ssh-key` already takes those.

**`sudo`** asks for the password, as today, without a code. Otherwise the way back would not work.

**New commands**, for administrators:

```
sudo thermo user list
sudo thermo user add NAME --role viewer
sudo thermo user role NAME operator
sudo thermo user remove NAME
sudo thermo user two-factor off NAME
sudo thermo activity [--user NAME] [--since 7d]
```

**Scripts that use the API** sign in with name and password today. For an account with a second factor that no longer works. Until there are access keys for scripts (question 7), they need an account of their own without one, with the smallest role that does.

## The cloud

A linked cloud may start updates if you allowed it, and nothing else. Roles don't change that: only an administrator can link it. People with an account in the cloud get no account on the router.

## Steps

Each is a pull request of its own, with tests, and useful alone.

| Step | What | Shown by |
|---|---|---|
| 1 | The table of roles in the API, sessions that know their role, and the user's name in the history | A test over every request with every role; without an entry it fails |
| 2 | Users: the commands, and a page in the web interface | A VM test: add, change, remove; sessions end at once; the last administrator stays |
| 3 | Two-factor sign-in with recovery codes | RFC 6238's own examples, a code used twice, a wrong clock, guessing from many addresses; the whole way in a VM |
| 4 | The web terminal and the sensitive actions ask for the code | A VM test |
| 5 | Requiring it for a role | A VM test: nobody is locked out by it |
| 6 | The log: sign-ins, changes and actions, the page, its end after so many days | A test over every request that changes something: without an entry it fails. A search for test passwords and keys in the whole log |
| 7 | VPN connections in the log | A VM test with a device that comes, goes, and sleeps |
| 8 | The copy for a log server | A VM test with a real syslog server: TLS, a wrong certificate, and an hour without it |

Steps 1, 2 and 6 belong together: names in a log are worth little while everybody shares one account.

An update from 0.2.1, and from 0.2.0, must keep today's administrators as they are; a VM test does that update.

## What this does not do

- Rights for single networks, such as "only the guest network".
- Signing in with Google, Microsoft or a company's directory.
- A list of the websites or servers that devices in your networks talk to.
- A log that is hidden, or that is kept for ever.
- Protection against someone who takes over the web server, or who has the disk.
- Safety from a false website that asks for password and code at the same time. Only passkeys give that.

## Questions for the owner

1. **Are three roles right?** Suggestion: yes, viewer, operator and administrator.
2. **May an operator change the configuration?** Suggestion: no. Whoever may do that can give themselves everything else.
3. **May a viewer see all devices and how much they use?** Suggestion: yes, with a clear sentence when you create one. The other way is a viewer who only sees whether the router and the internet work.
4. **Should administrators have to use two factors?** Suggestion: no, but the setup and the dashboard recommend it once.
5. **Should the console offer a way back for a lost password?** Suggestion: not in v0.2.2. It would let anybody with a screen and keyboard in. If you want it, it should need a restart and send an alert, and it needs its own plan.
6. **Should SSH ask for a code as well?** Suggestion: no, keys only, and a hint about security keys.
7. **Access keys for scripts, with a role and an end date?** Suggestion: yes, right after this, together with the requests for WireGuard devices that a company asked for.
8. **Passkeys?** Suggestion: later, once a router can have a name with a real certificate.
9. **How long should the log be kept?** Suggestion: 90 days, and 7 to 365 can be chosen.
10. **Should VPN connections be recorded from the start?** Suggestion: no, one switch turns them on. Changes and sign-ins are recorded from the start.
11. **May an administrator clear the log?** Suggestion: yes, only the whole log, and it leaves an entry and sends an alert.
12. **Is the copy for a log server part of v0.2.2?** Suggestion: yes. It is what companies ask for, and the only real protection against an administrator who tidies up.
