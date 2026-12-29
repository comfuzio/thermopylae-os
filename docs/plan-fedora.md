# Plan: the next Fedora, quickly

**Status: a plan. Nothing here is built.** Versions 0.3.x are kept for thermopylae-os on Fedora 46. Dates are from [Fedora's schedule](https://fedorapeople.org/groups/schedule/f-46/f-46-key-tasks.html), read on 29 December 2026. They often move by a week or two.

**Goal:** 0.3.0 within two weeks of Fedora 46, with the work done before and not after.

| Date | Fedora 46 | We |
|---|---|---|
| now | in development (Rawhide) | one place for the version, and a weekly trial build |
| 9 February 2027 | gets its own branch | the trial build follows the branch |
| 16 March | beta | all tests must pass; repair what does not |
| 6 April | final freeze | 0.3.0 test versions on our own router |
| 20 April | **released** | build from the final packages, all tests, sign |
| early May | | **0.3.0** |

Nothing that is built from a Fedora before its release is ever published.

## What is tied to Fedora 45 today

- The number itself, in about ten files: the build container, the image, the installer, the Docker edition, the signing scripts and the key for source packages.
- **Suricata**: more than 20 packages of Fedora 45 for each architecture, each with its checksum. `packages/suricata/lock` writes that list by itself.
- **The numbers of users and groups** (`image/ids.*.lock`). They must stay as they are, or files on `/var` belong to somebody else after the update. The build already compares them.
- **The kernel** starts from Fedora's settings, and stops if one that we need is lost.
- **What we rely on in programs**: names of options, formats of output, paths. Only tests find that.

## The tools

1. **One place for the number**, `build/fedora.env`. Every script reads it, and a check in CI refuses the number anywhere else. After that, trying another Fedora is one word: `FEDORA=46 build/image.sh`.
2. **A trial build each week**, in CI, for the coming Fedora: build the image, then the VM tests. It never blocks a pull request. It opens one issue when something breaks and closes it when it works again. So each problem comes alone, in the week that it appears.
3. **What changed**, as a table for each trial: packages that are new, gone, or have a new main version, the size of the image and the memory after the start. systemd, nftables, Kea, unbound, Podman and ppp come first, as most depends on them.
4. **The update across Fedoras**, as a VM test: from the last 0.2.x with a full setup to 0.3.0, and back. Nothing may be lost.
5. **One command for the change**: it sets the number, makes the lists of Suricata and the users again, and shows what to look at.

Step 1 and 2 are the ones that matter, and both can come with v0.2.2.

## After 0.3.0

- Fedora supports a version until about four weeks after the second next one. For Fedora 45 that is near the end of 2027.
- 0.2.x gets fixes until 31 July 2027, as its routers say. Moving to 0.3.0 is an update like any other, with the old version in the other slot.
- The weekly trial then builds Fedora 47.

## Questions for the owner

1. **Is two weeks after Fedora's release right?** Its first days bring many fixes. Suggested: yes.
2. **May the weekly trial use about 3 hours of CI at night?** It costs nothing for a public repository, but takes some of the 20 jobs that can run at once. Suggested: yes, on Sunday nights.
