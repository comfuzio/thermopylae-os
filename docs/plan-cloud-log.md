# Plan: a copy of the log in the cloud

**Status: a plan, with [questions for the owner](#questions-for-the-owner). Nothing here is built, and the cloud isn't open yet.** It builds on the log in [the plan for users](plan-users.md#the-log), which comes first. What it says about today was read in the code on 28 December 2026.

**What it is for:** a router was taken over, and somebody cleared its log. You still want to know who signed in, from where, and what was changed. So each entry also goes to a place that the router can add to, but never read or delete from.

## In short

- **Optional**, and part of the paid cloud. A router without it keeps its own log, and can send a copy to [a log server of your own](plan-users.md#a-copy-for-your-log-server) for free.
- **Within seconds** each entry is in the cloud. Clearing the log on the router changes nothing there.
- **Everybody can see that it is on.** It is not hidden.
- **It has an end:** one year, unless you choose otherwise.

## Who can do what

| | Add entries | Read | Delete |
|---|---|---|---|
| The router, or whoever took it over | yes | no | no |
| An administrator of the router | – | on the router only | on the router only |
| The owner of the cloud account | no | yes | yes, [after a wait](#deleting-is-slow-on-purpose) |
| People the owner gives the right | no | yes | no |
| Somebody with the owner's stolen password | no | no: it needs the second factor | no |

Each look at the log and each export is written down as well, and the owner of the account sees that.

## What it shows, and what it cannot

**It shows what happened until the takeover, and often the takeover itself:** the sign-in, its address, the new user, the opened port.

**It cannot promise more than that:**

- **From the moment of the takeover the router may lie.** Whoever controls it can send false entries or none. Entries that are already in the cloud stay as they are.
- **An attack that never signs in may leave no entry**, for example one through a fault in a program. The change that follows usually does.
- **Entries from the last seconds** can be lost, if the connection is cut first.
- **We run the cloud.** Whoever takes over our server could change what is there. A log server of your own is the way not to have to trust us.

## How it works

- **Numbers in a row.** Each entry has the next number, and the checksum of the one before it. The cloud takes no number twice and shows each gap, so nothing can be replaced or left out unnoticed.
- **Two times.** Each entry has the time of the router and the time it arrived. A clock that was turned back shows.
- **A new request**, `/v1/log`, signed with the router's key like the others. It has entries and gets back the last number that is stored. There is no request to read or delete.
- **The part that talks to the cloud has no rights**, as today. It gets the entries that are meant for the cloud from the service that writes the log, and cannot read the rest.
- **Without internet** the entries wait on the router, in the log it has anyway, and are sent later.
- **A flood** pushes nothing out. Above 5,000 entries a day the cloud keeps counts instead of single entries, and says so. Older entries always stay.
- **Size:** 200 entries a day, of about 400 bytes, are 30 MB for a router in a year.

### The router goes silent

The cloud notices when a router stops talking. It sends an alert after 15 minutes, by a way that does not go through the router. That may be an attack, and usually it is the internet connection or the power. The alert says so, and does not call it an attack.

It also sends one at once when the log on the router was cleared, when the copy was turned off, and when the numbers have a gap.

### Unlinking deletes nothing

Today a router can unlink itself, and whoever took it over can do that, too. So:

- Unlinking stops the copy. What is in the cloud stays until its end, or until the owner of the account deletes it there.
- The last entry says who unlinked it, and an alert goes out.
- A router that is installed again and linked again starts a new row. The old one stays beside it.

### Deleting is slow on purpose

The owner of the account can delete a router's log before its end. That needs the second factor, sends a mail, and happens after **seven days**. Until then it can be stopped. So a stolen account is not enough to remove the traces quickly.

A shorter time to keep it works the same way: it applies after seven days. Nobody can delete or change a single entry.

## It is open, not hidden

- **On the router**, the page "Activity" and the page "Cloud" say it to everybody who signs in: "A copy goes to the thermopylae-os cloud and is kept for one year."
- **Turning it on** takes an administrator of the router and the owner of the account. We cannot turn it on from the cloud.
- **In the documents**, [what the cloud gets](cloud.md) lists it. The contract has the details.
- **No hidden partition on the router.** Whoever takes over the router finds it, because the source code is public. And a firewall that keeps a secret record of people would deserve no trust.

It loses nothing by being open: knowing about the copy does not help to delete it.

## Privacy

- **The same entries as on the router**, with the same limits: no passwords, keys or codes, and never which websites or servers the devices in a network talk to.
- **VPN connections only if you record them**, and with a second switch for the copy. When a person was at home is worth more protection than who changed a port.
- **On our server in the EU**, encrypted on the disk and in the backups. Backups are gone 30 days after the end.
- **We don't read it.** If a customer asks for help, they allow it for one day, and each look is in their list.
- **The company that runs the router decides what the log is for**, and has to tell its people. We store it on its behalf. For that the EU requires a written agreement with fixed contents (GDPR, article 28). It must exist, checked by somebody who knows the law, before the first customer uses this. This plan is not legal advice.
- **When a contract ends**, the log can be downloaded for 30 days, and is then deleted.

## What changes in the plan for users

There it said that nothing goes to our cloud. Now: nothing goes there unless an administrator turns it on.

## Steps

| Step | Where | What | Shown by |
|---|---|---|---|
| 1 | Router | The log itself, with numbers and checksums from the start | [Step 6 there](plan-users.md#steps) |
| 2 | Cloud | Taking entries, the end after a year, the slow deletion | Tests: a number twice, a gap, a false checksum, a flood, another router's key, reading with a router's key |
| 3 | Router | Sending, the two switches, the sentence on the pages | A VM test: without internet for an hour, then nothing is missing |
| 4 | Cloud | The page, the export, who looked, the alerts | Browser tests |
| 5 | Both | **The attack:** in a VM, take over a router as `root`, clear its log, set back its clock, send false entries, unlink it | Everything from before is still in the cloud, and alerts went out |

The cloud needs accounts with a second factor before step 4.

## Questions for the owner

1. **Only in the paid cloud?** Suggestion: yes. Your own log server stays free, so nobody has to pay to be safe.
2. **How long?** Suggestion: one year, and 30 days to three years can be chosen.
3. **Seven days before a deletion happens?** Suggestion: yes. Long enough to notice a stolen account after a weekend.
4. **Should the entries be encrypted so that not even we can read them?** Suggestion: not at first. Then we could not send alerts about their contents or offer a search, and whoever loses the key loses the log. We say openly that we could read them. Later it can be a choice for companies.
5. **Who gets the alert about a silent router?** Suggestion: the owner of the account by mail, and up to five more addresses.
