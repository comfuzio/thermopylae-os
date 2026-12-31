# Plan: private images, and logins for registries

**Status: a plan for v0.2.2, asked for by the owner on 31 December 2026. Nothing here is built, and the [questions](#questions) are open.**

The aim: run your own private images on the router, from Docker Hub, GitHub or a registry of your own, with a different login for each project if you like.

## Today

- **Public images work from any registry** with a trusted certificate. The image has its full name, such as `ghcr.io/home-assistant/home-assistant:stable`.
- **There is no place for a login.** A private image fails with "the registry did not give ...".
- **Images are not built on the router.** A compose file with `build` is refused, and that stays. "GitHub" here means GitHub's registry, `ghcr.io`, not source code.

## What you get

**Settings → Containers → Logins for registries**, a list with **Add**:

| Field | Example |
|---|---|
| Name | `work`, `hobby` |
| Registry | Docker Hub, GitHub, GitLab, or the address of another one |
| User name | |
| Token | A password works where the registry allows it, but the page asks for a token |

- **Several logins for the same registry**, for example two for Docker Hub.
- **Each container chooses its login:** "None" or one from the list. The page offers only logins for the registry of its image. With exactly one that fits, it suggests that one.
- **Test:** the router asks the registry whether this login may read an image that you name, without downloading it.
- **Clear messages:** "the login is wrong or has expired", "this login may not read this image" and "too many downloads, try again later" instead of one general error. Some registries say "not found" for a private image, and then the message says that it may be private.
- The page explains which token to make, and to let it **only read**: on Docker Hub an access token with read permission, on GitHub a classic token with `read:packages`, [the only kind its registry accepts](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry).

A login is useful for public images, too: Docker Hub limits [how many downloads](https://docs.docker.com/docker-hub/usage/pulls/) are possible without one.

## How it works

```json
"registries": [
  {"name": "work",  "address": "docker.io", "username": "company", "token": "..."},
  {"name": "hobby", "address": "docker.io", "username": "me",      "token": "..."}
],
"containers": [
  {"name": "shop", "image": "docker.io/company/shop:3", "login": "work"}
]
```

- **One login file for each container.** When a container starts or is updated, the router writes a file with its one login, for root only and in memory, and gives it to Podman with `--authfile`. So a container can never use another project's login, and there is no order to guess.
- **The container never sees the token.**
- **The token is a secret of the configuration,** like the passwords of internet connections: shown as `hidden`, never in a log, an error or a problem report, and encrypted in the settings file.
- **A token is sent only to its own registry.** If the image of a container moves to another registry, the configuration is refused until its login fits.
- **An image that is already on the router keeps running** when the registry is down or the token has expired. Only updates fail.

## A registry of your own

A registry at home often has a certificate that nobody else trusts. The entry can hold **the certificate of its authority**, used for this registry only. Connections without encryption are not offered: the token would travel readable.

## With users and rights

Only administrators see and change logins, as with containers. See [the plan](plan-users.md).

## Risks

- **A stolen token** gives access to everything it may read. That is why the page asks for one that can only read.
- **Whoever may add containers can use every login** in the list. That is an administrator, who can change everything anyway.
- **An image that was downloaded with a login stays on the router**, and another container can use it without one, until it is removed.

## Steps

| Step | What | Size |
|---|---|---|
| 1 | Logins in the configuration, as secrets, and Podman with one file for each container | medium |
| 2 | The page, the choice in the container, and compose files that ask for a login | medium |
| 3 | The test, and clear messages | small |
| 4 | The certificate for a registry of your own | small |

**Tests in VMs**, with a registry of our own in the test: two logins with the same address, and each reads only its own image; a wrong and an expired token; the registry down while the container restarts; the token searched for in every log, answer and report. This also closes a gap: until now, no test downloads an image from a registry. Then by hand with a real private image on Docker Hub and on GitHub.

## Questions

1. **A login chosen for each container?** Recommended: yes. The other way, one login for everything under a name such as `docker.io/company`, is shorter for many containers but harder to understand.
2. **The certificate for your own registry in v0.2.2, too?** Recommended: yes, it is small.
3. **Never without encryption, also at home?** Recommended: yes.
