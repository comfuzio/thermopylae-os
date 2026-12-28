# Secure Boot on a real computer

With Secure Boot, the computer only starts what was signed with a key it trusts. thermopylae-os is signed with its own keys, not with Microsoft's. So the computer has to learn our keys once.

In a virtual machine with blank firmware variables (on Proxmox: an EFI disk without pre-enrolled keys), this happens by itself at the first start. There is nothing to do.

On a real computer you do it by hand, once. You need a screen and a keyboard on it. The names in the BIOS differ from maker to maker.

## Before you start

- Install with Secure Boot **off**: the computer doesn't know our keys yet.
- If another system on this computer needs Secure Boot, such as Windows, it may not start any more afterwards: our keys take the place of the ones in the BIOS.
- An add-in card whose own boot program is signed by Microsoft only, such as some graphics cards, may stay dark while the computer starts. If you have one, make sure that you can reset the BIOS (see your computer's manual).

## 1. Clear the old keys

1. Start the computer and open the BIOS, usually with **Del** or **F2**.
2. Find **Secure Boot**, usually under *Security* or *Boot*.
3. If there is a *Secure Boot Mode*, set it to **Custom**.
4. Choose **Reset to Setup Mode**, or *Clear Secure Boot keys*. Setup mode means: the computer has no keys, and takes ours.
5. Save and restart.

## 2. Enroll our keys

1. While the computer restarts, hold the **space bar** until the boot menu appears.
2. Choose **Enroll Secure Boot keys: auto**. A warning counts down: don't press a key, that would cancel it. Then the computer has the keys and restarts.

If this line is missing, the computer is not in setup mode: go back to step 1.

## 3. Turn Secure Boot on

Many computers store the keys but leave Secure Boot off. So open the BIOS once more:

1. Set **Secure Boot** to **Enabled**.
2. Leave the mode on **Custom**. Don't choose *Standard*, *Restore factory keys* or *Install default keys*: that brings Microsoft's keys back, and the router doesn't start any more.
3. Save and restart.

## 4. Check it

Log in and run:

```
bootctl status
```

It says `Secure Boot: enabled (user)`.

## If it doesn't start any more

Turn Secure Boot off in the BIOS. The router then starts as before, and nothing on it is lost. Then begin again with step 1.

## From a development image to a release

Development images and releases are signed with different keys. A computer trusts the keys of the image that it was enrolled with:

| Enrolled with | Starts development images | Starts releases |
|---|---|---|
| a release | no | yes |
| a development image, built while `release/keys/` had the release certificates | yes, from the same keys | yes |
| an older development image | yes, from the same keys | **no** |

A release never trusts a development key: those keys are not kept safe.

In the last case, enroll again. An update doesn't bring new Secure Boot keys, so do this before you change to a release:

1. Turn Secure Boot off in the BIOS.
2. Install the release.
3. Copy `PK.auth`, `KEK.auth` and `db.auth` from [`release/keys/auto/`](../release) of that release onto the router, into `/boot/loader/keys/auto/`. If you installed from the ISO, they are there already.
4. Do steps 1 to 4 above.
