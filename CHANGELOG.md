# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Unreleased

### BREAKING CHANGES

Filesystem confinement now refuses insecure Unix reconcile lock directories and
symlinked template source/include paths. Before upgrading, stop Bosun and provision
a persistent lock directory owned by the daemon UID/GID with mode `0700`. Repair
the configured directory with `chown DAEMON_UID:DAEMON_GID LOCK_DIR` and
`chmod 0700 LOCK_DIR`; an existing lock file must be a daemon-owned regular file
with mode `0600`. Use trusted root- or daemon-owned ancestors without group/other
write access (the validated root-owned sticky system temporary directory is the
exception). Follow the path-specific error to repair an unsafe ancestor or replace
a symlinked lock path before restarting Bosun. Windows lock behavior is unchanged.

Use physical directory paths for template sources and include roots; arbitrary
symlinked roots or ancestors are refused, apart from validated system aliases.
Replace each symlinked `.tmpl` entry with a regular file containing the intended
template before upgrading. Directory rendering now fails with the template path
and this remedy instead of silently skipping the link, so a partial render cannot
make previously deployed template output eligible for pruning.

SSH Git no longer silently disables host verification, and deploy SSH no longer
accepts first-contact keys implicitly.

Before upgrading, provision a persistent known_hosts file inside Bosun at
/config/known_hosts, or set BOSUN_SSH_KNOWN_HOSTS to its mounted path. Include the Git
and deploy hosts; copy any previously verified deploy-host entries from the container's
~/.ssh/known_hosts into this file before recreating the container. Git does not read
~/.ssh/known_hosts. Collect new candidate keys with `ssh-keyscan -p 22 HOST >
known_hosts.candidate`, inspect them with `ssh-keygen -lf known_hosts.candidate`, and
verify each retained SHA256 fingerprint against the host console or administrator
through an independent trusted channel before installing the entries. ssh-keyscan alone
does not authenticate a host. Deploys without a Bosun trust file still use strict
OpenSSH default stores; container-only pins must be persisted.

## [0.53.1](https://github.com/cameronsjo/bosun/compare/v0.53.0...v0.53.1) (2026-12-24)


### Bug Fixes

* **reconcile:** clear the project name before a rollback's compose up ([fc61708](https://github.com/cameronsjo/bosun/commit/fc6170842d446423c9445525b90b5d53c9b62acd))
* **reconcile:** clear the recorded project name after a rollback's compose up ([59c71e5](https://github.com/cameronsjo/bosun/commit/59c71e54571aa096c0f89a5f73ed10cdf422a05a))
* **reconcile:** clear the recorded project name only at compose up ([6003069](https://github.com/cameronsjo/bosun/commit/60030698288d2737bd96f400fff64fb828213403))
* **restore:** use the daemon's Compose project name ([5d65c00](https://github.com/cameronsjo/bosun/commit/5d65c0032c607c38c7713b3bd985dc418dade186))
* **restore:** use the daemon's Compose project name ([529a3ed](https://github.com/cameronsjo/bosun/commit/529a3ed809d61aaf2a5fbacc7f6c687c8b329663)), refs [#1033](https://github.com/cameronsjo/bosun/issues/1033)

## [0.53.0](https://github.com/cameronsjo/bosun/compare/v0.52.2...v0.53.0) (2026-12-24)


### Features

* select a named target with bosun restore --target ([7083770](https://github.com/cameronsjo/bosun/commit/7083770b91e84933fc58b4acadad59e85da68c23))


### Bug Fixes

* use the clone's project name and name the right appdata setting ([f027f95](https://github.com/cameronsjo/bosun/commit/f027f9533dec1b2c9629afa9eabb76d22d2815f5))

## [0.52.2](https://github.com/cameronsjo/bosun/compare/v0.52.1...v0.52.2) (2026-12-24)


### Bug Fixes

* close the leftover review nits from the [#790](https://github.com/cameronsjo/bosun/issues/790)-[#805](https://github.com/cameronsjo/bosun/issues/805) run ([9a50891](https://github.com/cameronsjo/bosun/commit/9a508916cb7d73cf4c94a31114512742379fd5cb))

## [0.52.1](https://github.com/cameronsjo/bosun/compare/v0.52.0...v0.52.1) (2026-12-24)


### Bug Fixes

* **backup:** read BOSUN_LOCAL_APPDATA in backup prune ([701972d](https://github.com/cameronsjo/bosun/commit/701972d493cefca14def300ccf97403d123e9138))
* **config:** read BOSUN_BACKUP_DIR and BOSUN_LOCAL_APPDATA ([99d02cf](https://github.com/cameronsjo/bosun/commit/99d02cf8da3b689b095d1450457deb039963c0ca))

## [0.52.0](https://github.com/cameronsjo/bosun/compare/v0.51.3...v0.52.0) (2026-12-24)


### Features

* **backup:** add bosun backup prune --legacy ([b52e711](https://github.com/cameronsjo/bosun/commit/b52e711e9473515d833911acc1e2b03afd5c864c))

## [0.51.3](https://github.com/cameronsjo/bosun/compare/v0.51.2...v0.51.3) (2026-12-24)


### Bug Fixes

* **reconcile:** give a changed host key its own guidance and gate it on ssh exit 255 ([14d1e7a](https://github.com/cameronsjo/bosun/commit/14d1e7a9e2dab5e8c88e75ee5cf05e072c12e193))

## [0.51.2](https://github.com/cameronsjo/bosun/compare/v0.51.1...v0.51.2) (2026-12-24)


### Bug Fixes

* **manifest:** stop template recursion through include from overflowing the stack ([a47c53f](https://github.com/cameronsjo/bosun/commit/a47c53f6eb51dafb4bf7fef38bb9f34280c2da21))
* **reconcile:** exclude an aliased backup root and fail on unexaminable paths ([1efad3c](https://github.com/cameronsjo/bosun/commit/1efad3cedd9f4a878ee0413d7339692af5f1d008))
* **restore:** put backed-up files back at their live paths ([e7a29fe](https://github.com/cameronsjo/bosun/commit/e7a29fe568d6f7461386899c943314667f9e5ca8))

## [0.51.1](https://github.com/cameronsjo/bosun/compare/v0.51.0...v0.51.1) (2026-12-24)


### Bug Fixes

* **daemon:** refuse API container restarts under dry run ([f4e6ff4](https://github.com/cameronsjo/bosun/commit/f4e6ff42e239515215d5a68b0eb79b0a8558f614))

## [0.51.0](https://github.com/cameronsjo/bosun/compare/v0.50.19...v0.51.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.
* **config:** a root-level project_name in bosun.yaml now applies to the default target on the first reconcile after upgrading, which moves its containers to that Compose project without a git change. Before upgrading, take the old project down (normally docker compose -p compose down, without -v). Otherwise old containers collide on container names or ports, or run twice against the same volumes. If bosun itself was started with bosun yacht up, the first deploy would also remove the bosun container as an orphan. To prevent that, set remove_orphans to false, or keep the stack in its current project by giving a lone default target the project_name compose.

### Bug Fixes

* **config:** apply root-level project_name on hot reload ([f68c1d1](https://github.com/cameronsjo/bosun/commit/f68c1d16708b532346cc314d7111e271b11952cc))
* **config:** apply root-level project_name on hot reload ([9e906e3](https://github.com/cameronsjo/bosun/commit/9e906e390bf32f9a8abba970a7719ce7b8ccb200))
* **config:** apply root-level project_name on hot reload ([63215ee](https://github.com/cameronsjo/bosun/commit/63215ee57cf12435cfceda05034190b418172cdd))
* **config:** apply root-level project_name on hot reload ([e77b55f](https://github.com/cameronsjo/bosun/commit/e77b55f219e52a03409f1feebf4b21801557a9c4))
* **config:** apply root-level project_name on hot reload ([c230c9f](https://github.com/cameronsjo/bosun/commit/c230c9fdc030fc490f3a7682ee070efd8395f705))
* **config:** apply root-level project_name on hot reload ([c656133](https://github.com/cameronsjo/bosun/commit/c656133e3e64b137ed13b5a63493dd6c33802515))
* **config:** apply root-level project_name on hot reload ([122b925](https://github.com/cameronsjo/bosun/commit/122b9250cbeecbed49b800e226ae969a87b2b81e))
* **config:** apply root-level project_name on hot reload ([b1793be](https://github.com/cameronsjo/bosun/commit/b1793be6650c0b38938692c09079300808d44522))

## [0.50.19](https://github.com/cameronsjo/bosun/compare/v0.50.18...v0.50.19) (2026-12-23)


### Bug Fixes

* **reconcile:** run post-sync hooks owed by a failed deploy ([68850a3](https://github.com/cameronsjo/bosun/commit/68850a3240cce7bb5a19e77c7bcf7edfb10b9727))

## [0.50.18](https://github.com/cameronsjo/bosun/compare/v0.50.17...v0.50.18) (2026-12-23)


### Bug Fixes

* **daemon:** tell a first deployment from lost deploy state in drift checks ([7475ded](https://github.com/cameronsjo/bosun/commit/7475ded6657ad552f98e09617e4b0a74757a7c12))
* **reconcile:** bound secret decryption with a deadline that kills key-service work ([16c677a](https://github.com/cameronsjo/bosun/commit/16c677a55e6a55ffa37bd87cc142d7bdcfaa3313))
* **reconcile:** report a failing replica beside a healthy one in drift ([2ae9ae4](https://github.com/cameronsjo/bosun/commit/2ae9ae4eb975114a24e9d6f0800617e6efe218dd))

## [0.50.17](https://github.com/cameronsjo/bosun/compare/v0.50.16...v0.50.17) (2026-12-23)


### Bug Fixes

* **reconcile:** bound command stderr and keep its last 16 KiB ([1436c46](https://github.com/cameronsjo/bosun/commit/1436c46eca13aac85c876681a916c66fb2b337a0))

## [0.50.16](https://github.com/cameronsjo/bosun/compare/v0.50.15...v0.50.16) (2026-12-23)


### Bug Fixes

* **upgrade:** accept list-form labels in the Traefik compose file ([22338a5](https://github.com/cameronsjo/bosun/commit/22338a5f80e07b93d6b895f93e0b110b86d9ef63))

## [0.50.15](https://github.com/cameronsjo/bosun/compare/v0.50.14...v0.50.15) (2026-12-23)


### Bug Fixes

* **cmd:** repair status, log, lint, doctor, daemon-status and crew logs ([fbbec53](https://github.com/cameronsjo/bosun/commit/fbbec53a178a64bb0d2bf9f93ab525627754b178))

## [0.50.14](https://github.com/cameronsjo/bosun/compare/v0.50.13...v0.50.14) (2026-12-23)


### Bug Fixes

* **alert:** hide webhook tokens in alert status ([3550343](https://github.com/cameronsjo/bosun/commit/3550343e20cbe1eff399216a424ecce4b746fc18))

## [0.50.13](https://github.com/cameronsjo/bosun/compare/v0.50.12...v0.50.13) (2026-12-23)


### Bug Fixes

* **cmd:** return after exit when rollback has no project root ([fe4873f](https://github.com/cameronsjo/bosun/commit/fe4873faebbdf39f307db4e00308662135c5cabf))

## [0.50.12](https://github.com/cameronsjo/bosun/compare/v0.50.11...v0.50.12) (2026-12-20)


### Bug Fixes

* **reconcile:** classify loose files by directory, not by a slash check ([1a2a5fa](https://github.com/cameronsjo/bosun/commit/1a2a5fa6bda0ca07a7fb95edd6caade5db4f87c7))
* **reconcile:** skip loose top-level files in deploy discovery ([16d909b](https://github.com/cameronsjo/bosun/commit/16d909b0774b7ea56755fd5888659ff8d736c8f5))

## [0.50.11](https://github.com/cameronsjo/bosun/compare/v0.50.10...v0.50.11) (2026-12-20)


### Bug Fixes

* **reconcile:** end the remote backup tar when the ssh client goes away ([a3e8833](https://github.com/cameronsjo/bosun/commit/a3e8833f6d4035e04ced9d0094fa6376031438d4))
* **reconcile:** refuse a lock file on a filesystem that ignores flock ([90d97e0](https://github.com/cameronsjo/bosun/commit/90d97e0b31d4c2542621c7945b3bf001240592b0))

## [0.50.10](https://github.com/cameronsjo/bosun/compare/v0.50.9...v0.50.10) (2026-12-17)


### Bug Fixes

* **reconcile:** bound template render and post-sync hooks with their own deadlines ([#971](https://github.com/cameronsjo/bosun/issues/971)) ([ab4bebe](https://github.com/cameronsjo/bosun/commit/ab4bebe798491e684eec812f5a5aec7c4f54cfe4))

## [0.50.9](https://github.com/cameronsjo/bosun/compare/v0.50.8...v0.50.9) (2026-12-14)


### Bug Fixes

* **daemon:** end the clean interval when a refused self-heal is rolled back ([5dff54b](https://github.com/cameronsjo/bosun/commit/5dff54b030d44434b557a52d1328f22b0705964a))
* **daemon:** keep self-heal budget until drift stays clean for an hour ([5499e6d](https://github.com/cameronsjo/bosun/commit/5499e6d24e8e8d8ef0100b48f44ac5cea9ddf11a))
* **reconcile:** fail compose up errors unrelated to health ([c53c098](https://github.com/cameronsjo/bosun/commit/c53c098188804b053596cef1491178359e4ada34))
* **reconcile:** tolerate pre-existing unhealthy dependencies without recreate ([15520c9](https://github.com/cameronsjo/bosun/commit/15520c9fbb5157284f901218efe39654ec5e629b))

## [0.50.8](https://github.com/cameronsjo/bosun/compare/v0.50.7...v0.50.8) (2026-12-14)


### Bug Fixes

* **reconcile:** pass BatchMode on every deploy ssh leg and re-check staging identity ([6df9484](https://github.com/cameronsjo/bosun/commit/6df94842d1fa794b84bcb591eca36fe11756911f))

## [0.50.7](https://github.com/cameronsjo/bosun/compare/v0.50.6...v0.50.7) (2026-12-13)


### Bug Fixes

* **cmd:** print CLI errors once, edit merge-key Traefik services, write upgrade files safely ([00e6d5c](https://github.com/cameronsjo/bosun/commit/00e6d5c8b9c5179ebe1c723dde1b5935ee6249e5))
* **cmd:** refuse a merge key under services in upgrade traefik ([32efeaf](https://github.com/cameronsjo/bosun/commit/32efeafb252094cf4fcafaaee137e54f441d861d))

## [0.50.6](https://github.com/cameronsjo/bosun/compare/v0.50.5...v0.50.6) (2026-12-13)


### Bug Fixes

* **reconcile:** build the one-shot and daemon config from one env builder ([ca96b2d](https://github.com/cameronsjo/bosun/commit/ca96b2da2b1a8f69b4cb7312b36553dd58e9d152))

## [0.50.5](https://github.com/cameronsjo/bosun/compare/v0.50.4...v0.50.5) (2026-12-13)


### Bug Fixes

* **daemon:** report a recovered startup reconcile, pin signal cleanup ([af4b777](https://github.com/cameronsjo/bosun/commit/af4b77702f11aa53d6601e9daa532f3b7bd23a8c))

## [0.50.4](https://github.com/cameronsjo/bosun/compare/v0.50.3...v0.50.4) (2026-12-13)


### Bug Fixes

* **create:** validate service name before building paths ([c804ae8](https://github.com/cameronsjo/bosun/commit/c804ae8cba3c9bf110154b971be51a74e021e12f))

## [0.50.3](https://github.com/cameronsjo/bosun/compare/v0.50.2...v0.50.3) (2026-12-13)


### Bug Fixes

* **reconcile:** read sync, critical and drift-ignore env lists in the CLI ([278d324](https://github.com/cameronsjo/bosun/commit/278d324581d6e841f62dca89e9327c00e5cd7295))
* **reconcile:** read sync, critical and drift-ignore env lists in the CLI ([c834db4](https://github.com/cameronsjo/bosun/commit/c834db4ddca402d5f4dd84fb4e70b0804843563b))
* **restore:** list and complete only timestamped backup names ([4ed40aa](https://github.com/cameronsjo/bosun/commit/4ed40aa0d149646c87b4997d15c15c125ce56125))
* **restore:** list and complete only timestamped backup names ([77f13d4](https://github.com/cameronsjo/bosun/commit/77f13d4275dd7dbfd4898df865d00cd93b721675))

## [0.50.2](https://github.com/cameronsjo/bosun/compare/v0.50.1...v0.50.2) (2026-12-13)


### Bug Fixes

* **daemon:** honour REPO_DIR/STAGING_DIR/BACKUP_DIR/LOG_DIR under systemd ([422a6fa](https://github.com/cameronsjo/bosun/commit/422a6fae88d75aa1c4e760384b2028e9d76e7a28))
* **daemon:** honour REPO_DIR/STAGING_DIR/BACKUP_DIR/LOG_DIR under systemd ([2d77a22](https://github.com/cameronsjo/bosun/commit/2d77a226de7e49d9273a14391111ef7b650eebfa))

## [0.50.1](https://github.com/cameronsjo/bosun/compare/v0.50.0...v0.50.1) (2026-12-13)


### Bug Fixes

* **cmd:** resolve the linted directory before finding its repository ([a2b0557](https://github.com/cameronsjo/bosun/commit/a2b05576c657b0f134d54cd287bc3c40477f5f05))
* **reconcile:** give leftover reserved files their own advice ([0b60c28](https://github.com/cameronsjo/bosun/commit/0b60c28bcc8225a27f8c1b428957d7027a410d7e))
* **reconcile:** name the cause when go-git refuses a path ([8754b8d](https://github.com/cameronsjo/bosun/commit/8754b8d579c1d844f6a6dc98e39cbe9b7cd5292d))
* **reconcile:** name the cause when go-git refuses a path ([dec25d7](https://github.com/cameronsjo/bosun/commit/dec25d7190e111d479a01c12aeca1f774487d482))

## [0.50.0](https://github.com/cameronsjo/bosun/compare/v0.49.25...v0.50.0) (2026-12-05)


### ⚠ BREAKING CHANGES

* **webhook:** a deployment whose webhook secret is the literal change-me now gets 403 on every webhook trigger unless BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true. A deployment that sets WEBHOOK_SECRET and GITHUB_WEBHOOK_SECRET to different values now gets 403 on every webhook trigger; set one of them, or both to the same value. On the receiver, a generic /webhook request whose X-Signature is invalid is now rejected even when X-Hub-Signature-256 is valid. Upgrade the daemon and the bosun webhook receiver together: a receiver built before this change does not read the daemon's secret-conflict flag.
* **reconcile:** templates that call env, expandenv, or getHostByName fail to parse. Replace the earlier documented pattern     {{- $secrets := fromJson (env "SOPS_SECRETS") -}} and references such as $secrets.apps.myapp.db_password with the data context, for example {{ .apps.myapp.db_password }}.
* **reconcile:** Before upgrading, stop Bosun and provision a persistent Unix lock directory owned by the daemon UID/GID with mode 0700; an existing lock file must be daemon-owned, regular and mode 0600. Repair unsafe ancestors or symlinked lock paths named by the actionable error. Use physical template source/include directory paths, apart from validated system aliases, and replace each symlinked .tmpl entry with a regular template file. Such entries now abort directory rendering. Windows lock behavior is unchanged.
* **reconcile:** Unix reconcile locks now require a daemon-owned 0700 lock parent and an owner-only 0600 lock file. Template sources and include paths must resolve through trusted physical directories and ancestors. Before upgrading, stop bosun, ensure the configured lock parent is owned by the daemon and chmod 0700, ensure the lock file is daemon-owned and chmod 0600, and replace untrusted source or include symlink paths with trusted physical directories before restarting.
* **reconcile:** SSH Git now refuses missing trust files and deploy SSH no longer accepts unpinned first-contact keys. Before upgrading, provision a persistent known_hosts file inside Bosun at /config/known_hosts, or set BOSUN_SSH_KNOWN_HOSTS to its mounted path. Include the Git and deploy hosts; copy any previously verified deploy-host entries from the container's ~/.ssh/known_hosts into this file before recreating the container. Git does not read ~/.ssh/known_hosts. Collect new candidate keys with `ssh-keyscan -p 22 HOST > known_hosts.candidate`, inspect them with `ssh-keygen -lf known_hosts.candidate`, and verify each retained SHA256 fingerprint against the host console or administrator through an independent trusted channel before installing the entries. ssh-keyscan alone does not authenticate a host. Deploys without a Bosun trust file still use strict OpenSSH default stores; container-only pins must be persisted.

### Features

* **reconcile:** add compose_ignore for unmanaged compose-directory entries ([6809993](https://github.com/cameronsjo/bosun/commit/680999380f7f50c89c5fc92408f16b2e849aa38c))
* **reconcile:** add compose_ignore for unmanaged compose-directory entries ([f07314f](https://github.com/cameronsjo/bosun/commit/f07314f579a84db54264fb31f012dce7de227169))
* **reconcile:** add pre_deploy_hooks that can block a deploy ([7ea062d](https://github.com/cameronsjo/bosun/commit/7ea062d9c5fbaee0c8800e6f23adcc33348dec99))
* **reconcile:** add pre_deploy_hooks that can block a deploy ([1bab859](https://github.com/cameronsjo/bosun/commit/1bab859d9191b43c48ac5aa1b25ce3cf49c49e0d))
* **reconcile:** distinguish interrupted attempts ([#626](https://github.com/cameronsjo/bosun/issues/626)) ([5e4e517](https://github.com/cameronsjo/bosun/commit/5e4e5177cbc76681c5aff5ae18c9aed0b2df621f))
* **reconcile:** match the daemon's config and add --no-alerts ([#677](https://github.com/cameronsjo/bosun/issues/677)) ([93c439c](https://github.com/cameronsjo/bosun/commit/93c439c6b1da96316a3812589bf6fab9b1eb7c29))
* **reconcile:** run compose up only on compose files that changed ([51023be](https://github.com/cameronsjo/bosun/commit/51023be638f9ed9aea9b6180248af6fce007c7fc))
* **reconcile:** run compose up only on compose files that changed ([4aed4fb](https://github.com/cameronsjo/bosun/commit/4aed4fbe25d529da8d0e543d994527e64e8cc841)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)
* **scripts:** add the rollback drill harness and close the canary plan ([#689](https://github.com/cameronsjo/bosun/issues/689)) ([974e784](https://github.com/cameronsjo/bosun/commit/974e784ef56e4e08eab48e4e0fc1244d821feeb3))
* **scripts:** upgrade bosun through a shadow render and watched cutover ([#672](https://github.com/cameronsjo/bosun/issues/672)) ([7e1e1a7](https://github.com/cameronsjo/bosun/commit/7e1e1a782b8b3c3cbe1899d3d28c9d636bdfc71d))
* **update:** verify self-update release checksums ([#607](https://github.com/cameronsjo/bosun/issues/607)) ([4f6e2d8](https://github.com/cameronsjo/bosun/commit/4f6e2d85331c466f5302278636cb2382bfdcb758))


### Bug Fixes

* **alert:** bound Twilio error responses ([a1c796b](https://github.com/cameronsjo/bosun/commit/a1c796bd53be33bc67cb343e5a6590f66f60e131))
* **alert:** keep the webhook URL out of failed-send logs and errors ([#939](https://github.com/cameronsjo/bosun/issues/939)) ([a2a3c46](https://github.com/cameronsjo/bosun/commit/a2a3c46816fd469ac64b817b6fde1b3d5106ed70)), closes [#937](https://github.com/cameronsjo/bosun/issues/937)
* **alert:** resolve alert config in one place ([#884](https://github.com/cameronsjo/bosun/issues/884)) ([bc5c283](https://github.com/cameronsjo/bosun/commit/bc5c2835667a09ec19bd4ebf8bf47390f07205f0))
* **canary:** tmpfs the lock dir so the shadow render can take its lock ([#686](https://github.com/cameronsjo/bosun/issues/686)) ([60ff188](https://github.com/cameronsjo/bosun/commit/60ff1885b77b00f88d7a18ebbdaa314a4ab15880))
* **ci:** recover releases after invalid app credentials ([7390404](https://github.com/cameronsjo/bosun/commit/7390404e357165c62868fb85056a7ffac4c5c7ad))
* **cmd:** harden bosun render (0600 atomic writes, containment, exit codes) and validate breaker --target ([#867](https://github.com/cameronsjo/bosun/issues/867)) ([4725a1c](https://github.com/cameronsjo/bosun/commit/4725a1caf6f79a9fa64b50b526a8f78abcc50d2f))
* **cmd:** pin standalone render template sources ([f25d1d6](https://github.com/cameronsjo/bosun/commit/f25d1d6d4153fc232ba0e1e8f07f6209f78a9706))
* **cmd:** preserve alert test error semantics ([#575](https://github.com/cameronsjo/bosun/issues/575)) ([273d92b](https://github.com/cameronsjo/bosun/commit/273d92b6577dea0447279ee245ff636b6f61bd19))
* **cmd:** stabilize compose service completions ([db406fb](https://github.com/cameronsjo/bosun/commit/db406fba78a6021a3514e07ad69cabef949d9a16))
* **cmd:** wire Cloudflare tunnel config and repair create templates ([#881](https://github.com/cameronsjo/bosun/issues/881)) ([9d9297e](https://github.com/cameronsjo/bosun/commit/9d9297e70929dc57e5c1c243004cf9c3bc12b73d))
* **config:** resolve alert gates independently ([842fda7](https://github.com/cameronsjo/bosun/commit/842fda7a511b10008f618b25b2a978d47813c0e8))
* **config:** resolve alert gates independently ([9fd8cc9](https://github.com/cameronsjo/bosun/commit/9fd8cc95eb012dd8fc7f381ec19c87e1f9e6fe73))
* **container:** persist writable deploy state ([e446b56](https://github.com/cameronsjo/bosun/commit/e446b56124a67a77b7fa7c86db8c4748891f6078)), closes [#478](https://github.com/cameronsjo/bosun/issues/478)
* correct the SSH trust spec delta and restart-breaker scope reports ([#719](https://github.com/cameronsjo/bosun/issues/719)) ([#720](https://github.com/cameronsjo/bosun/issues/720)) ([ac00108](https://github.com/cameronsjo/bosun/commit/ac00108b893ada0929bfcc7805e6ced4c6db1e9a))
* **daemon:** API write deadline, shutdown logs, bounded reads ([#882](https://github.com/cameronsjo/bosun/issues/882)) ([2e3db6d](https://github.com/cameronsjo/bosun/commit/2e3db6d343a4b3bac2be71178cec8dbbd881828b))
* **daemon:** bound public health responses ([110b863](https://github.com/cameronsjo/bosun/commit/110b863d41f6883e120bacb90a39f272dcc151fb))
* **daemon:** drift alert state, poll interval, readiness ([#879](https://github.com/cameronsjo/bosun/issues/879)) ([17634ef](https://github.com/cameronsjo/bosun/commit/17634efc32b48fbb33b13e6c5136d5a147d86f71))
* **daemon:** fan drift and health checks across deployment targets ([9c770bc](https://github.com/cameronsjo/bosun/commit/9c770bce21dffc0cd18bd9510c83229d796e4f92))
* **daemon:** fan drift and health checks across deployment targets ([a81cb57](https://github.com/cameronsjo/bosun/commit/a81cb5772cef2d8d741ba91ca3c952833a9376c9))
* **daemon:** ignore generic webhook pushes to untracked branches ([574d861](https://github.com/cameronsjo/bosun/commit/574d86154d26cb0f83459464d7b51cdf8df3f064)), closes [#728](https://github.com/cameronsjo/bosun/issues/728)
* **daemon:** preserve client response read errors ([d1acaaf](https://github.com/cameronsjo/bosun/commit/d1acaaf4db148e539a237dfc7eb9492ed7dae462))
* **daemon:** preserve partial-config widget compatibility ([03427e1](https://github.com/cameronsjo/bosun/commit/03427e1455a0d585b283cc90ef26810fdacf7f28)), closes [#347](https://github.com/cameronsjo/bosun/issues/347)
* **daemon:** refuse oversized webhook bodies with 413 instead of truncating ([#822](https://github.com/cameronsjo/bosun/issues/822)) ([dd47a65](https://github.com/cameronsjo/bosun/commit/dd47a655f005801839ad235b345733536f858df4))
* **daemon:** separate target diagnostics from liveness ([90c9a15](https://github.com/cameronsjo/bosun/commit/90c9a153245d02dcd9944d41a30de7bfbe695920)), closes [#347](https://github.com/cameronsjo/bosun/issues/347)
* **daemon:** stop holding reconcileMu across drift-check I/O ([#852](https://github.com/cameronsjo/bosun/issues/852)) ([4201b60](https://github.com/cameronsjo/bosun/commit/4201b6064bca52562bba767882388c7976a07f9d))
* **daemon:** the dry-run drift tick observes only ([#862](https://github.com/cameronsjo/bosun/issues/862)) ([6b34634](https://github.com/cameronsjo/bosun/commit/6b3463426ef6ae82b8baa713ab8769469ea54698))
* **deploy:** pin the directory deploy above the service directory ([23c5d98](https://github.com/cameronsjo/bosun/commit/23c5d9823192582db59af2c7bf794a34943ec418))
* **deps:** pin Bosun's direct HTTPS downgrade refusal ([05c3b26](https://github.com/cameronsjo/bosun/commit/05c3b26631c09ca9f79141e2444445902b9205ba))
* **deps:** retain redirect security checks with updated Go dependencies ([1617934](https://github.com/cameronsjo/bosun/commit/1617934f67e17fc4c4bc7949922cc3decbbd59dd))
* **deps:** retain redirect security checks with updated Go dependencies ([0738c51](https://github.com/cameronsjo/bosun/commit/0738c515928e3e6e0d29996644f38edb975aa4ef)), closes [#698](https://github.com/cameronsjo/bosun/issues/698)
* **dev:** harden agent disk guard limits ([c5c69e4](https://github.com/cameronsjo/bosun/commit/c5c69e4b399721fb3a3a9ef702b181438a4be378))
* **docker:** make response reads cancellation-safe ([#579](https://github.com/cameronsjo/bosun/issues/579)) ([c97290f](https://github.com/cameronsjo/bosun/commit/c97290fe7e69f2942ba50ac35f4c852a42c747f6))
* **docker:** report container CPU on cgroup v2 and survive counter resets ([#845](https://github.com/cameronsjo/bosun/issues/845)) ([7c0068d](https://github.com/cameronsjo/bosun/commit/7c0068d8efa314ad63b0d0f4bb13fd568ff04852))
* **docs:** make the &lt;no value&gt; hook example portable and fail-closed ([ef683a2](https://github.com/cameronsjo/bosun/commit/ef683a2e6e54d9d8198c47e1c0c359c3dfdc7bb3))
* **fileutil:** bind nested pinned directory entries ([d828f46](https://github.com/cameronsjo/bosun/commit/d828f465b69c390bd8c73f80583398a2b58af8cf))
* **fileutil:** bound equal-hash comparisons ([6de24f5](https://github.com/cameronsjo/bosun/commit/6de24f596aca30aa60c802f0564638a086dee6c2))
* **fileutil:** consume checked source opener metadata result ([733374e](https://github.com/cameronsjo/bosun/commit/733374e8979580f0b36b3ad334ff62ad67aa36d3))
* **fileutil:** log verified pinned destination size ([8a8bde2](https://github.com/cameronsjo/bosun/commit/8a8bde22985ad2db903057a097ba6141d2afa6f0))
* **fileutil:** pin deploy destination writes to a root handle ([d82b8e4](https://github.com/cameronsjo/bosun/commit/d82b8e4fee2f40bca7145dd8d20ec5004be04c11))
* **fileutil:** preserve pinned copy errors and logs ([5e4c6d6](https://github.com/cameronsjo/bosun/commit/5e4c6d6fae1b44b8130a86f4a51ee2d553962580))
* **fileutil:** preserve Windows fs path validation ([d5a0774](https://github.com/cameronsjo/bosun/commit/d5a0774201e2a3a29425f5641659456e818e42b6))
* **fileutil:** refuse an escaping destination instead of skipping the write ([b3a3e0a](https://github.com/cameronsjo/bosun/commit/b3a3e0aa1f3cf93a453081151cd223046024fceb))
* **fileutil:** refuse symlinked and special-file sources without following or blocking ([#913](https://github.com/cameronsjo/bosun/issues/913)) ([9b62e6c](https://github.com/cameronsjo/bosun/commit/9b62e6cf7ea1c861b8e0070adf8632d73443adc2))
* **fileutil:** reject blocking special files ([#605](https://github.com/cameronsjo/bosun/issues/605)) ([c1340fc](https://github.com/cameronsjo/bosun/commit/c1340fcff569b76749ab8d20784da98e27a2cb04))
* **fileutil:** use addressable logger for pinned copies ([0b9434c](https://github.com/cameronsjo/bosun/commit/0b9434c05de256fdc6cbf42f449103c25fb0131c))
* **ingress:** authorize credential reads and harden trigger output ([a5bef2b](https://github.com/cameronsjo/bosun/commit/a5bef2b0e4a316eb72fa007beac16d67f1f427bf))
* **ingress:** authorize secret reads and reject unsigned receiver triggers ([d74c648](https://github.com/cameronsjo/bosun/commit/d74c648d003e184be856fc89909f66a137c79690))
* **ingress:** restore controls after observed negative-control failures ([27204fb](https://github.com/cameronsjo/bosun/commit/27204fb2bed63b2999a4b634c3226e78baa66776))
* **ingress:** restore ref diagnostics after verified sink regression ([35953a9](https://github.com/cameronsjo/bosun/commit/35953a9906d7bbc6687f70bd542630bead7a1044))
* **ingress:** sanitize daemon ref diagnostics and API trigger sources ([b8f2fa5](https://github.com/cameronsjo/bosun/commit/b8f2fa58b80e29592e0045b39fa05924a660a2bb))
* **init:** stop ignoring bosun.yaml in starter .gitignore and fix generated systemd units ([#868](https://github.com/cameronsjo/bosun/issues/868)) ([d4f035a](https://github.com/cameronsjo/bosun/commit/d4f035adbe43596931095cb8a89cf26669c62ec2))
* **lock:** preserve lock inode across releases ([a012e2c](https://github.com/cameronsjo/bosun/commit/a012e2caaa7699d22b62b22298b14f7671536e18))
* **log:** preserve configured writers in daemon mode ([2536faa](https://github.com/cameronsjo/bosun/commit/2536faafbb92eeecdb8ee629b46ccacc1f88d6e1))
* **manifest:** bound template include depth and contain template and chart names ([#836](https://github.com/cameronsjo/bosun/issues/836)) ([db661e8](https://github.com/cameronsjo/bosun/commit/db661e86d84dbeb125b1582fbf7093c6d9794aae))
* **manifest:** DeepMerge preserves endpoint maps, merges list env/labels, never aliases base ([#820](https://github.com/cameronsjo/bosun/issues/820)) ([d7b53f5](https://github.com/cameronsjo/bosun/commit/d7b53f542d7130bf65a0276419c994af9b8bf6b4))
* **manifest:** provision diamonds, .yaml loading, name containment; ports label parsing ([#829](https://github.com/cameronsjo/bosun/issues/829)) ([66cde8e](https://github.com/cameronsjo/bosun/commit/66cde8e59e03727f79b71d90802aca24a2b99e1b))
* **manifest:** synchronize template cache ([#606](https://github.com/cameronsjo/bosun/issues/606)) ([ab11496](https://github.com/cameronsjo/bosun/commit/ab11496c42e4007c962f8c50a988356c9ece7a19))
* **migrate:** keep migrated manifests valid and fail on a bad file ([#888](https://github.com/cameronsjo/bosun/issues/888)) ([c7236dc](https://github.com/cameronsjo/bosun/commit/c7236dcb5e0651bff851150ced8a84323aafd4e7))
* **ops:** exclude stderr from drill version probes ([15f5db9](https://github.com/cameronsjo/bosun/commit/15f5db9fa774fb9f839fab6af8948af208ba415c)), closes [#691](https://github.com/cameronsjo/bosun/issues/691)
* **preflight:** reject unusable SSH key paths ([#601](https://github.com/cameronsjo/bosun/issues/601)) ([bc73ee2](https://github.com/cameronsjo/bosun/commit/bc73ee27041715afcc89c9bfec505018daef3adf))
* **reconcile:** a dry run persists no deploy state ([#857](https://github.com/cameronsjo/bosun/issues/857)) ([c9da66d](https://github.com/cameronsjo/bosun/commit/c9da66da78d150d0ecb7932db314d0315a04f41b))
* **reconcile:** bind directory fingerprints to root handles ([a199d25](https://github.com/cameronsjo/bosun/commit/a199d2543c9208d521d07d1956837681f6801274))
* **reconcile:** bind transition staging and cleanup to parent handles ([ab510e5](https://github.com/cameronsjo/bosun/commit/ab510e503662944af6323b783aeff813c42ed822))
* **reconcile:** bind Windows relative renames to handles ([15c596d](https://github.com/cameronsjo/bosun/commit/15c596d1cb7d417563ac69eae99614db96e7b467))
* **reconcile:** bound every rollback by the cap plus the grace ([6ce7c2a](https://github.com/cameronsjo/bosun/commit/6ce7c2ad40bcc0f7519d188855a033ae97081892))
* **reconcile:** bound post-cap rollbacks with a shared grace ([5e031c2](https://github.com/cameronsjo/bosun/commit/5e031c26fccb65e780f0441f919d0c80cbb44257))
* **reconcile:** bound remote compose, rollback and health gate deadlines; fail safe on incomplete diff trees ([#912](https://github.com/cameronsjo/bosun/issues/912)) ([0495bf1](https://github.com/cameronsjo/bosun/commit/0495bf131a8b95dabd1242fc25f0bf6b0ef7c7db))
* **reconcile:** cap the whole reconcile cycle and move the test clock ([4ae2fe4](https://github.com/cameronsjo/bosun/commit/4ae2fe48eb4eb58ebdd575c579405405c5695b2b))
* **reconcile:** carry host-key remediation through deploy errors ([5510a21](https://github.com/cameronsjo/bosun/commit/5510a21579605c76f91e798ebe4949cbd33d4614))
* **reconcile:** catch host-deleted unmanaged compose entries ([cf60d02](https://github.com/cameronsjo/bosun/commit/cf60d02cb36c894c80544ce151f6f39cfa65ffe8)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)
* **reconcile:** confine filesystem writes and locks ([7d2ec95](https://github.com/cameronsjo/bosun/commit/7d2ec95771c633faa282ca6f12f540a34aca89f2))
* **reconcile:** correct cleanup parameter and render error scope ([d0c7be3](https://github.com/cameronsjo/bosun/commit/d0c7be3dd3e8db596ecf62508cc8bdfde4a224a6))
* **reconcile:** create the reconcile lock owner-only ([d0088e5](https://github.com/cameronsjo/bosun/commit/d0088e5e24c8cb0ce2f16eadc78bb0fcadf54255))
* **reconcile:** create Windows lock parents before acquisition ([c6f57ae](https://github.com/cameronsjo/bosun/commit/c6f57ae5c52552addd0b2f56d821fdb0752e08e3))
* **reconcile:** defer backup retention until success ([3adad60](https://github.com/cameronsjo/bosun/commit/3adad60ddf85bbcc11f3bcdc823bab9c386151ee))
* **reconcile:** do not take the alerter method value before the nil guard ([a516814](https://github.com/cameronsjo/bosun/commit/a516814855c83cc2214a5b499c3cbeee6e3b5616))
* **reconcile:** document SSH trust upgrade requirements ([41c7e38](https://github.com/cameronsjo/bosun/commit/41c7e38918157991ed201dc20410dd2e78683d1d))
* **reconcile:** drop the unpinned mkdir before the pinned single-file write ([6bd2c11](https://github.com/cameronsjo/bosun/commit/6bd2c11f9d2af541fc582dddc35a76bf02f66eba))
* **reconcile:** enforce git network timeouts and make failure alerts retractable ([#656](https://github.com/cameronsjo/bosun/issues/656)) ([1e2c602](https://github.com/cameronsjo/bosun/commit/1e2c602c2df47d67929c0699387035bcdb15e051))
* **reconcile:** fail closed on SSH host trust ([6e496de](https://github.com/cameronsjo/bosun/commit/6e496de25ce5f07d9cf50e95a6b462e485568ce6))
* **reconcile:** fail closed on unmanaged compose-directory entries ([1097d55](https://github.com/cameronsjo/bosun/commit/1097d55fa23dfcbfe2e1b6f11546c01ff08ccc0a)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)
* **reconcile:** fail closed on unresolved restart scope ([ddae61b](https://github.com/cameronsjo/bosun/commit/ddae61b086d399cfbfafe6b7a4d8dea3a914c2cc))
* **reconcile:** fail fast on permanent remote extract errors and clean deploy targets ([#821](https://github.com/cameronsjo/bosun/issues/821)) ([f9335aa](https://github.com/cameronsjo/bosun/commit/f9335aaabdeb42aecfdc5ca9ff6d722d692833d4))
* **reconcile:** fail safe on untracked compose inputs (review round 1) ([6cd3ae6](https://github.com/cameronsjo/bosun/commit/6cd3ae64bc6b8361077acf7b1f95ce500511f4e2)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)
* **reconcile:** fix restart-breaker partial-stop state loss, health poll 60s stall, unset HOME SSH paths, and empty unraid_ip ([#870](https://github.com/cameronsjo/bosun/issues/870)) ([796a710](https://github.com/cameronsjo/bosun/commit/796a710859442b4c1bafad100e82789725c89b2e))
* **reconcile:** give each compose file its own deadline ([02252ce](https://github.com/cameronsjo/bosun/commit/02252ce4fb67af291635292496a000ad5728251f))
* **reconcile:** give each compose file its own deadline ([9c056b5](https://github.com/cameronsjo/bosun/commit/9c056b580e362cb21a4d2bd12b8641ad6055b616))
* **reconcile:** ground FUSE hook fallback behavior ([#634](https://github.com/cameronsjo/bosun/issues/634)) ([aaa182a](https://github.com/cameronsjo/bosun/commit/aaa182ac47f38222f0cc6f946c75b70351e7ed30))
* **reconcile:** harden pre-deploy hooks per security review ([de38103](https://github.com/cameronsjo/bosun/commit/de3810390ac732619f40ee171785c5fefe1221d7))
* **reconcile:** harden Windows rename buffer layout ([a93ef02](https://github.com/cameronsjo/bosun/commit/a93ef02e1c92ae0616c5dcc2432d5001a4bc100e))
* **reconcile:** isolate BackupDir per named target ([#854](https://github.com/cameronsjo/bosun/issues/854)) ([1a30277](https://github.com/cameronsjo/bosun/commit/1a30277b38be31ce8e6efa4cc68789549a84e46b))
* **reconcile:** keep BOSUN_TARGETS compose_ignore across reloads; warn on ignored compose files ([c00450b](https://github.com/cameronsjo/bosun/commit/c00450b143e215b9d28b3e105ae700e1d921824e))
* **reconcile:** keep BOSUN_TARGETS ownership, default empty hook action, guard the deploy_paths skip ([#903](https://github.com/cameronsjo/bosun/issues/903)) ([9c15d20](https://github.com/cameronsjo/bosun/commit/9c15d20425125f19b895f9805dd586c7454dab10))
* **reconcile:** keep crash-loop detail, honor tripped breaker, share presence rule ([4941f70](https://github.com/cameronsjo/bosun/commit/4941f701d5d8f8992d3785d1b9fb89addf59c6b9))
* **reconcile:** keep interruption debt across failed runs, reword recovery ([2efc466](https://github.com/cameronsjo/bosun/commit/2efc466cee3f777cfcf73136386c4a3ecee2b4dc))
* **reconcile:** make local sync cancellation-safe ([#572](https://github.com/cameronsjo/bosun/issues/572)) ([3465a0e](https://github.com/cameronsjo/bosun/commit/3465a0e69820616389d6dc66ac89c8d9dd70e6c4))
* **reconcile:** match symlinked compose dirs and stop the inspected container ID ([85bf136](https://github.com/cameronsjo/bosun/commit/85bf136079f8942612df5ae4cb3c9d44a7e183ad))
* **reconcile:** name the known_hosts file bosun reads in host-key errors ([63b77c2](https://github.com/cameronsjo/bosun/commit/63b77c2b88c0c4f53bdfd1aee2a00683dcb28503))
* **reconcile:** name the known_hosts file bosun reads in host-key errors ([6c3ee80](https://github.com/cameronsjo/bosun/commit/6c3ee80f23a2acd115adb6882fbc4b3772c97756))
* **reconcile:** observe one stable container per service; watch every container in the restart breaker ([#856](https://github.com/cameronsjo/bosun/issues/856)) ([6225514](https://github.com/cameronsjo/bosun/commit/62255141233f7ea47f50211c618357cdc817e2af))
* **reconcile:** owe an interruption recovery only after delivery ([73f7aa8](https://github.com/cameronsjo/bosun/commit/73f7aa8235850b1471b52547bf2158c35bf86d5b))
* **reconcile:** pin the rollback extraction root against chained symlinks ([d5b4a14](https://github.com/cameronsjo/bosun/commit/d5b4a14069de9f6c13e62f94928a16923e8a5d75))
* **reconcile:** pre-deploy hook follow-ups from [#757](https://github.com/cameronsjo/bosun/issues/757) review ([fce653a](https://github.com/cameronsjo/bosun/commit/fce653a8f24b08bf7bae8fe92eea2c9b7184e251))
* **reconcile:** pre-deploy hook follow-ups from [#757](https://github.com/cameronsjo/bosun/issues/757) review ([50fddcd](https://github.com/cameronsjo/bosun/commit/50fddcde70259f8d1ce913fd828c9d7d9eb28725))
* **reconcile:** refuse symlinked templates instead of following them ([23088e4](https://github.com/cameronsjo/bosun/commit/23088e43af50183fb9c8bbe7fc6a11a6311c53d2))
* **reconcile:** reject rollback link chains and template omissions ([42a4d1a](https://github.com/cameronsjo/bosun/commit/42a4d1a2b3d85348c94fdf4521a12f02930bdb06))
* **reconcile:** reject SSH trust candidate inspection errors ([8936a89](https://github.com/cameronsjo/bosun/commit/8936a8959a4474249ce4e8580ebc3fad30025992))
* **reconcile:** reject unknown post-sync hook actions at validation ([#942](https://github.com/cameronsjo/bosun/issues/942)) ([2194699](https://github.com/cameronsjo/bosun/commit/2194699b8cd0f1b6d76055565d30af8d1c2bb36c))
* **reconcile:** reject unsafe target sets ([#639](https://github.com/cameronsjo/bosun/issues/639)) ([0a9f5d4](https://github.com/cameronsjo/bosun/commit/0a9f5d4ac885de5ff617a113a9801edea47ef67b))
* **reconcile:** remove env and network functions from template Sprig map ([#841](https://github.com/cameronsjo/bosun/issues/841)) ([57153dd](https://github.com/cameronsjo/bosun/commit/57153dddc22744a8de34d4f543ced7d767329f2b))
* **reconcile:** report actual Unix lock ancestor paths ([c326f5a](https://github.com/cameronsjo/bosun/commit/c326f5a2510b846795f63f5adc3e7fe46e6ed5f3))
* **reconcile:** report unresolved restart scope posture ([7fb1c42](https://github.com/cameronsjo/bosun/commit/7fb1c42f4c8e498676599553fca8c60beb03ae0d))
* **reconcile:** require Compose label ownership before the restart breaker stops a container ([087e904](https://github.com/cameronsjo/bosun/commit/087e904263601e4e67963aa2dd8d3f812f4483ec))
* **reconcile:** require Compose label ownership before the restart breaker stops a container ([f506351](https://github.com/cameronsjo/bosun/commit/f5063514f4738f2544f5a06ed69438e9113642a1))
* **reconcile:** resolve hardlinked symlink aliases after extraction ([8107b04](https://github.com/cameronsjo/bosun/commit/8107b04deb2f3d84f082cd2374fb332bb8388844))
* **reconcile:** restore empty-scope guard after negative proof ([befc6f8](https://github.com/cameronsjo/bosun/commit/befc6f8775eac36e9c356b2c522995400d36bf90))
* **reconcile:** restore fail-closed SSH host trust after negative proof ([1dd299c](https://github.com/cameronsjo/bosun/commit/1dd299c211601664a64c0fa34dbcaa1eb94447bd))
* **reconcile:** restore filesystem confinement ([0d20fec](https://github.com/cameronsjo/bosun/commit/0d20fec1bd06d46b53599bd6c28a637dedd04d5e))
* **reconcile:** restore fix3 controls after behavioral proof ([9bd19c6](https://github.com/cameronsjo/bosun/commit/9bd19c61d0fbe5807a38bc6286d063dfdf8ae609))
* **reconcile:** restore restart posture diagnostics after proof ([bde612f](https://github.com/cameronsjo/bosun/commit/bde612f18a605044e1d42928a7044ab7b04e17d9))
* **reconcile:** restore trusted lock parent and source preflight ([7ed6eb2](https://github.com/cameronsjo/bosun/commit/7ed6eb2f98abd2bf49729750bafb53a7df40a2fc))
* **reconcile:** retain Windows rename parents through native calls ([b5633df](https://github.com/cameronsjo/bosun/commit/b5633df1d954ce0862abc7ea1192f11878a1f341))
* **reconcile:** say when a run renders without secrets ([#681](https://github.com/cameronsjo/bosun/issues/681)) ([f8fe39a](https://github.com/cameronsjo/bosun/commit/f8fe39abd29dfdfd5f3e9710f12beff8cb254f99))
* **reconcile:** send a recovery alert after an interruption alert ([28041b6](https://github.com/cameronsjo/bosun/commit/28041b6ddff6b6b17a62c6d9a3b0017a5be88b5a))
* **reconcile:** send a recovery alert after an interruption alert ([4b92565](https://github.com/cameronsjo/bosun/commit/4b92565f8ccb9e1eb1fbb7d2847408106af04cd0))
* **reconcile:** skip build services in the floating-tag warning ([21fdf20](https://github.com/cameronsjo/bosun/commit/21fdf201902e2ae8d763af1a85094c7ba77b510c))
* **reconcile:** skip orphan pass when a compose file failed without rollback ([1b55c76](https://github.com/cameronsjo/bosun/commit/1b55c76555323b55cd04e2eb06ba5c1664a7e1dc))
* **reconcile:** skip orphan pass when a compose file failed without rollback ([043060d](https://github.com/cameronsjo/bosun/commit/043060d407e2c1187c60962582b14fb212da9b79))
* **reconcile:** skip restart breaker with unresolved scope ([ce53fc3](https://github.com/cameronsjo/bosun/commit/ce53fc300acd01da120126b4147f9fbdb7350659))
* **reconcile:** stream single-file remote deploys over SSH instead of scp ([#901](https://github.com/cameronsjo/bosun/issues/901)) ([5d8d1b2](https://github.com/cameronsjo/bosun/commit/5d8d1b25899c019ae5e43d726a040a58811b9a3f))
* **reconcile:** treat a crash-looping container as present, not missing ([f6ea449](https://github.com/cameronsjo/bosun/commit/f6ea4497ffa1eaac7960fab0a63566d74475b1af))
* **reconcile:** treat a crash-looping container as present, not missing ([e3c3058](https://github.com/cameronsjo/bosun/commit/e3c3058592c32dc4be84baf6fee14ca8a0c2c947))
* **reconcile:** treat registry ports as part of the host in image drift ([#846](https://github.com/cameronsjo/bosun/issues/846)) ([f37b527](https://github.com/cameronsjo/bosun/commit/f37b5270f443364460e27b50fa7835a941c9411d))
* **reconcile:** use root metadata for directory walks ([c6d9fcb](https://github.com/cameronsjo/bosun/commit/c6d9fcb165bbdc870bd907aa7171124a39acdf7a))
* **reconcile:** validate mounted secrets before startup ([#574](https://github.com/cameronsjo/bosun/issues/574)) ([28994fb](https://github.com/cameronsjo/bosun/commit/28994fb65a5df9979b283dd84fc42ca0902aa6da))
* **reconcile:** validate SOPS_AGE_KEY content with SOPS's own parsing rules ([#911](https://github.com/cameronsjo/bosun/issues/911)) ([e093508](https://github.com/cameronsjo/bosun/commit/e09350898369702ded3ca5d78db2daf0e3424638))
* **reconcile:** warn when a service sits on a floating image tag ([0b3a864](https://github.com/cameronsjo/bosun/commit/0b3a8648b72fb69860e23ad802d645e02a806a80))
* **reconcile:** warn when a service sits on a floating image tag ([f6890d5](https://github.com/cameronsjo/bosun/commit/f6890d5cfc1d0e3c15a61dface3836f5041649c6))
* **scripts:** derive the expected version instead of pinning it ([#661](https://github.com/cameronsjo/bosun/issues/661)) ([4e4e4e5](https://github.com/cameronsjo/bosun/commit/4e4e4e54464818e8229c309b5ff62c55e6680e0b))
* **scripts:** harden the canary after the Task 6 security review ([#678](https://github.com/cameronsjo/bosun/issues/678)) ([07635a4](https://github.com/cameronsjo/bosun/commit/07635a4fc55d2a691760a0fc1def523a071694cd))
* **scripts:** signal rollback drill image version drift ([8c4fb30](https://github.com/cameronsjo/bosun/commit/8c4fb305096d7e9f3fea108fcd640f18a5cbf149))
* **scripts:** signal rollback drill image version drift ([08fd5a4](https://github.com/cameronsjo/bosun/commit/08fd5a4418e5a2f323d7e104948ad83840ca8d91))
* **security:** bind filesystem roots and locks to handles ([e3caf22](https://github.com/cameronsjo/bosun/commit/e3caf22c8f5819106daba5e3b962ea2b18290daa))
* **security:** close source and transition descriptor races ([2fed333](https://github.com/cameronsjo/bosun/commit/2fed333af1e38335ae4745da71af197c8982ce62))
* **sentry,retry,deadline:** reuse global Sentry hub, guard nil OpError/EOF, fix canceled-parent cycle budget ([#866](https://github.com/cameronsjo/bosun/issues/866)) ([49297a6](https://github.com/cameronsjo/bosun/commit/49297a69eb412cb633c0a087de74ab3477a1a365))
* **sentry:** synchronize lifecycle state ([eef5a5f](https://github.com/cameronsjo/bosun/commit/eef5a5fa9b89126ef01b32645a29e61a24f6bf11))
* **snapshot,cmd:** confine restore sources and wire snapshot lifecycle ([#823](https://github.com/cameronsjo/bosun/issues/823)) ([2fbc968](https://github.com/cameronsjo/bosun/commit/2fbc968be2889785e04a50e91609cd734ba56f62))
* **snapshot:** preserve rollback failure causes ([99211eb](https://github.com/cameronsjo/bosun/commit/99211ebbc025dfe54190759a3b576ad5315217f7))
* **telemetry:** validate OTLP endpoint URLs ([cbb4388](https://github.com/cameronsjo/bosun/commit/cbb4388fe3f584915633fed881f1613e6cb1093d))
* **tunnel:** make hostname cache race-safe ([fea5f05](https://github.com/cameronsjo/bosun/commit/fea5f0593bba4877921146c570bbfb70739c012d))
* **update:** handle development version checks safely ([27efc3a](https://github.com/cameronsjo/bosun/commit/27efc3a8aab3e4f102d45b30bbb77c5f52b8d8a3))
* **update:** propagate cancellation and command failures ([#602](https://github.com/cameronsjo/bosun/issues/602)) ([1f80dae](https://github.com/cameronsjo/bosun/commit/1f80dae94148ddae82793207ce6be169cb596acf))
* **upgrade:** declare shadow volumes external under their live name ([1a38e9f](https://github.com/cameronsjo/bosun/commit/1a38e9f7de69c90751924afe64780a4c66eadb64))
* **upgrade:** keep dynamic config, replace flags, and fail with a non-zero exit ([#883](https://github.com/cameronsjo/bosun/issues/883)) ([83ce6a3](https://github.com/cameronsjo/bosun/commit/83ce6a333325a745c6e0570d1415e033b27ea319))
* **upgrade:** let the canary and the image pass the 0.45.0 lock and SSH trust checks ([7215185](https://github.com/cameronsjo/bosun/commit/721518544a8375a6db29f12c064f2e12f3ad1b9c))
* **upgrade:** let the canary and the image pass the 0.45.0 lock and SSH trust checks ([4c7085d](https://github.com/cameronsjo/bosun/commit/4c7085d0914209301759660be752d976301517fb))
* **upgrade:** mirror the daemon's known_hosts lookup and pin the lock dir test ([cedfdac](https://github.com/cameronsjo/bosun/commit/cedfdac680394236f04782c6e1be89167caf71c4))
* **upgrade:** mount named-volume known_hosts in the shadow compose files ([211198a](https://github.com/cameronsjo/bosun/commit/211198af44a8235f9cce7298e376de19e92384fe))
* **upgrade:** mount named-volume known_hosts in the shadow compose files ([ccd986a](https://github.com/cameronsjo/bosun/commit/ccd986a4a996a933b58f4154b022e47aa6205662))
* **validate:** build the full dry run from the reconcile configuration ([#886](https://github.com/cameronsjo/bosun/issues/886)) ([74cf178](https://github.com/cameronsjo/bosun/commit/74cf17839773ffe10e7ec5754ef4fddbc20a6095))
* **validate:** isolate full dry-run deploy state ([facb319](https://github.com/cameronsjo/bosun/commit/facb319f23e21a7c04ef9cde3133924dd96c79c6))
* **validate:** isolate full dry-run deploy state ([41a1aa0](https://github.com/cameronsjo/bosun/commit/41a1aa0c5333e13be044f0388e3cc67803ca2bf2))
* **webhook:** /webhook/manual accepts only force, source, and nonce, and refuses bodies a webhook endpoint already handled ([016d5c6](https://github.com/cameronsjo/bosun/commit/016d5c60dfc5d22efc19832a2c898af589bb5a5b))
* **webhook:** /webhook/manual accepts only force, source, and nonce, and refuses bodies a webhook endpoint already handled ([a7a5300](https://github.com/cameronsjo/bosun/commit/a7a5300255ac243315ead3756032320862ab97dd))
* **webhook:** /webhook/manual accepts only force, source, and nonce, and refuses bodies a webhook endpoint already handled ([e7da8b4](https://github.com/cameronsjo/bosun/commit/e7da8b410653c5717aab5f0026a41ec4133a9a33))
* **webhook:** /webhook/manual accepts only force, source, and nonce, and refuses bodies a webhook endpoint already handled ([64d7c6b](https://github.com/cameronsjo/bosun/commit/64d7c6bd6c900d969d272727811e09cb908e7d72))
* **webhook:** a repeated non-empty body to the generic /webhook within an hour is now ignored; send an empty body, vary it, or use /webhook/manual with a nonce ([016d5c6](https://github.com/cameronsjo/bosun/commit/016d5c60dfc5d22efc19832a2c898af589bb5a5b))
* **webhook:** a repeated non-empty body to the generic /webhook within an hour is now ignored; send an empty body, vary it, or use /webhook/manual with a nonce ([a7a5300](https://github.com/cameronsjo/bosun/commit/a7a5300255ac243315ead3756032320862ab97dd))
* **webhook:** a repeated non-empty body to the generic /webhook within an hour is now ignored; send an empty body, vary it, or use /webhook/manual with a nonce ([e7da8b4](https://github.com/cameronsjo/bosun/commit/e7da8b410653c5717aab5f0026a41ec4133a9a33))
* **webhook:** a repeated non-empty body to the generic /webhook within an hour is now ignored; send an empty body, vary it, or use /webhook/manual with a nonce ([64d7c6b](https://github.com/cameronsjo/bosun/commit/64d7c6bd6c900d969d272727811e09cb908e7d72))
* **webhook:** apply the generic branch filter in the standalone receiver ([918dc30](https://github.com/cameronsjo/bosun/commit/918dc3098c9fb981c456b86427dbcf027ccf6f70))
* **webhook:** filter receiver provider pushes on the tracked branch ([b9c4f6b](https://github.com/cameronsjo/bosun/commit/b9c4f6bf0c6ad002ae7872c6b5d59941998d8fa1))
* **webhook:** filter receiver provider pushes on the tracked branch ([3f476d8](https://github.com/cameronsjo/bosun/commit/3f476d893a95a628dadc7804afc2ff4abe3f52f1)), closes [#740](https://github.com/cameronsjo/bosun/issues/740)
* **webhook:** ignore branch-delete pushes and drop replayed deliveries ([016d5c6](https://github.com/cameronsjo/bosun/commit/016d5c60dfc5d22efc19832a2c898af589bb5a5b))
* **webhook:** ignore branch-delete pushes and drop replayed deliveries ([a7a5300](https://github.com/cameronsjo/bosun/commit/a7a5300255ac243315ead3756032320862ab97dd))
* **webhook:** ignore branch-delete pushes and drop replayed deliveries ([e7da8b4](https://github.com/cameronsjo/bosun/commit/e7da8b410653c5717aab5f0026a41ec4133a9a33))
* **webhook:** ignore branch-delete pushes and drop replayed deliveries ([64d7c6b](https://github.com/cameronsjo/bosun/commit/64d7c6bd6c900d969d272727811e09cb908e7d72))
* **webhook:** ignore generic webhook pushes to untracked branches ([37568e3](https://github.com/cameronsjo/bosun/commit/37568e3b62c06f2ae558ef48d2ccb96cd8c1c083))
* **webhook:** resolve the webhook secret and generic signature header one way on daemon and receiver ([#833](https://github.com/cameronsjo/bosun/issues/833)) ([cf2e510](https://github.com/cameronsjo/bosun/commit/cf2e5109be970fa06a1cc40cdef75aedfbab81fe))
* **webui:** export BOSUN_API_URL, inject bearer token server-side, preserve nginx security headers ([#826](https://github.com/cameronsjo/bosun/issues/826)) ([9fe427f](https://github.com/cameronsjo/bosun/commit/9fe427f3d929feeaa5096239900850bc8ce19d1f))


### Performance Improvements

* **daemon,docker,cmd:** no Docker I/O on /metrics, parallel container stats, filtered lookups, shared drift client ([#910](https://github.com/cameronsjo/bosun/issues/910)) ([89d926a](https://github.com/cameronsjo/bosun/commit/89d926a74adef5dc4d800368015e6230ef770eee))
* **reconcile:** verify backups in one pass, ensure single-file parent once, linear managed-dir check ([c4977b1](https://github.com/cameronsjo/bosun/commit/c4977b19e23cd5d14255fdb41e3bad7f2d21b858))

## [0.49.25](https://github.com/cameronsjo/bosun/compare/v0.49.24...v0.49.25) (2026-12-05)


### Bug Fixes

* **init:** stop ignoring bosun.yaml in starter .gitignore and fix generated systemd units ([#868](https://github.com/cameronsjo/bosun/issues/868)) ([d4f035a](https://github.com/cameronsjo/bosun/commit/d4f035adbe43596931095cb8a89cf26669c62ec2))

## [0.49.24](https://github.com/cameronsjo/bosun/compare/v0.49.23...v0.49.24) (2026-12-05)


### Bug Fixes

* **sentry,retry,deadline:** reuse global Sentry hub, guard nil OpError/EOF, fix canceled-parent cycle budget ([#866](https://github.com/cameronsjo/bosun/issues/866)) ([49297a6](https://github.com/cameronsjo/bosun/commit/49297a69eb412cb633c0a087de74ab3477a1a365))

## [0.49.23](https://github.com/cameronsjo/bosun/compare/v0.49.22...v0.49.23) (2026-12-05)


### Bug Fixes

* **cmd:** harden bosun render (0600 atomic writes, containment, exit codes) and validate breaker --target ([#867](https://github.com/cameronsjo/bosun/issues/867)) ([4725a1c](https://github.com/cameronsjo/bosun/commit/4725a1caf6f79a9fa64b50b526a8f78abcc50d2f))

## [0.49.22](https://github.com/cameronsjo/bosun/compare/v0.49.21...v0.49.22) (2026-12-05)


### Bug Fixes

* **reconcile:** reject unknown post-sync hook actions at validation ([#942](https://github.com/cameronsjo/bosun/issues/942)) ([2194699](https://github.com/cameronsjo/bosun/commit/2194699b8cd0f1b6d76055565d30af8d1c2bb36c))

## [0.49.21](https://github.com/cameronsjo/bosun/compare/v0.49.20...v0.49.21) (2026-12-03)


### Bug Fixes

* **alert:** keep the webhook URL out of failed-send logs and errors ([#939](https://github.com/cameronsjo/bosun/issues/939)) ([a2a3c46](https://github.com/cameronsjo/bosun/commit/a2a3c46816fd469ac64b817b6fde1b3d5106ed70)), closes [#937](https://github.com/cameronsjo/bosun/issues/937)

## [0.49.20](https://github.com/cameronsjo/bosun/compare/v0.49.19...v0.49.20) (2026-11-26)


### Performance Improvements

* **reconcile:** verify backups in one pass, ensure single-file parent once, linear managed-dir check ([c4977b1](https://github.com/cameronsjo/bosun/commit/c4977b19e23cd5d14255fdb41e3bad7f2d21b858))

## [0.49.19](https://github.com/cameronsjo/bosun/compare/v0.49.18...v0.49.19) (2026-11-26)


### Bug Fixes

* **reconcile:** validate SOPS_AGE_KEY content with SOPS's own parsing rules ([#911](https://github.com/cameronsjo/bosun/issues/911)) ([e093508](https://github.com/cameronsjo/bosun/commit/e09350898369702ded3ca5d78db2daf0e3424638))

## [0.49.18](https://github.com/cameronsjo/bosun/compare/v0.49.17...v0.49.18) (2026-11-26)


### Bug Fixes

* **fileutil:** refuse symlinked and special-file sources without following or blocking ([#913](https://github.com/cameronsjo/bosun/issues/913)) ([9b62e6c](https://github.com/cameronsjo/bosun/commit/9b62e6cf7ea1c861b8e0070adf8632d73443adc2))
* **reconcile:** bound remote compose, rollback and health gate deadlines; fail safe on incomplete diff trees ([#912](https://github.com/cameronsjo/bosun/issues/912)) ([0495bf1](https://github.com/cameronsjo/bosun/commit/0495bf131a8b95dabd1242fc25f0bf6b0ef7c7db))

## [0.49.17](https://github.com/cameronsjo/bosun/compare/v0.49.16...v0.49.17) (2026-11-26)


### Performance Improvements

* **daemon,docker,cmd:** no Docker I/O on /metrics, parallel container stats, filtered lookups, shared drift client ([#910](https://github.com/cameronsjo/bosun/issues/910)) ([89d926a](https://github.com/cameronsjo/bosun/commit/89d926a74adef5dc4d800368015e6230ef770eee))

## [0.49.16](https://github.com/cameronsjo/bosun/compare/v0.49.15...v0.49.16) (2026-11-26)


### Bug Fixes

* **reconcile:** keep BOSUN_TARGETS ownership, default empty hook action, guard the deploy_paths skip ([#903](https://github.com/cameronsjo/bosun/issues/903)) ([9c15d20](https://github.com/cameronsjo/bosun/commit/9c15d20425125f19b895f9805dd586c7454dab10))

## [0.49.15](https://github.com/cameronsjo/bosun/compare/v0.49.14...v0.49.15) (2026-11-26)


### Bug Fixes

* **reconcile:** stream single-file remote deploys over SSH instead of scp ([#901](https://github.com/cameronsjo/bosun/issues/901)) ([5d8d1b2](https://github.com/cameronsjo/bosun/commit/5d8d1b25899c019ae5e43d726a040a58811b9a3f))

## [0.49.14](https://github.com/cameronsjo/bosun/compare/v0.49.13...v0.49.14) (2026-11-26)


### Bug Fixes

* **reconcile:** isolate BackupDir per named target ([#854](https://github.com/cameronsjo/bosun/issues/854)) ([1a30277](https://github.com/cameronsjo/bosun/commit/1a30277b38be31ce8e6efa4cc68789549a84e46b))

## [0.49.13](https://github.com/cameronsjo/bosun/compare/v0.49.12...v0.49.13) (2026-11-26)


### Bug Fixes

* **validate:** build the full dry run from the reconcile configuration ([#886](https://github.com/cameronsjo/bosun/issues/886)) ([74cf178](https://github.com/cameronsjo/bosun/commit/74cf17839773ffe10e7ec5754ef4fddbc20a6095))

## [0.49.12](https://github.com/cameronsjo/bosun/compare/v0.49.11...v0.49.12) (2026-11-26)


### Bug Fixes

* **migrate:** keep migrated manifests valid and fail on a bad file ([#888](https://github.com/cameronsjo/bosun/issues/888)) ([c7236dc](https://github.com/cameronsjo/bosun/commit/c7236dcb5e0651bff851150ced8a84323aafd4e7))

## [0.49.11](https://github.com/cameronsjo/bosun/compare/v0.49.10...v0.49.11) (2026-11-26)


### Bug Fixes

* **daemon:** API write deadline, shutdown logs, bounded reads ([#882](https://github.com/cameronsjo/bosun/issues/882)) ([2e3db6d](https://github.com/cameronsjo/bosun/commit/2e3db6d343a4b3bac2be71178cec8dbbd881828b))

## [0.49.10](https://github.com/cameronsjo/bosun/compare/v0.49.9...v0.49.10) (2026-11-26)


### Bug Fixes

* **alert:** resolve alert config in one place ([#884](https://github.com/cameronsjo/bosun/issues/884)) ([bc5c283](https://github.com/cameronsjo/bosun/commit/bc5c2835667a09ec19bd4ebf8bf47390f07205f0))

## [0.49.9](https://github.com/cameronsjo/bosun/compare/v0.49.8...v0.49.9) (2026-11-26)


### Bug Fixes

* **upgrade:** keep dynamic config, replace flags, and fail with a non-zero exit ([#883](https://github.com/cameronsjo/bosun/issues/883)) ([83ce6a3](https://github.com/cameronsjo/bosun/commit/83ce6a333325a745c6e0570d1415e033b27ea319))

## [0.49.8](https://github.com/cameronsjo/bosun/compare/v0.49.7...v0.49.8) (2026-11-26)


### Bug Fixes

* **daemon:** drift alert state, poll interval, readiness ([#879](https://github.com/cameronsjo/bosun/issues/879)) ([17634ef](https://github.com/cameronsjo/bosun/commit/17634efc32b48fbb33b13e6c5136d5a147d86f71))

## [0.49.7](https://github.com/cameronsjo/bosun/compare/v0.49.6...v0.49.7) (2026-11-26)


### Bug Fixes

* **cmd:** wire Cloudflare tunnel config and repair create templates ([#881](https://github.com/cameronsjo/bosun/issues/881)) ([9d9297e](https://github.com/cameronsjo/bosun/commit/9d9297e70929dc57e5c1c243004cf9c3bc12b73d))

## [0.49.6](https://github.com/cameronsjo/bosun/compare/v0.49.5...v0.49.6) (2026-11-25)


### Bug Fixes

* **reconcile:** observe one stable container per service; watch every container in the restart breaker ([#856](https://github.com/cameronsjo/bosun/issues/856)) ([6225514](https://github.com/cameronsjo/bosun/commit/62255141233f7ea47f50211c618357cdc817e2af))

## [0.49.5](https://github.com/cameronsjo/bosun/compare/v0.49.4...v0.49.5) (2026-11-25)


### Bug Fixes

* **daemon:** the dry-run drift tick observes only ([#862](https://github.com/cameronsjo/bosun/issues/862)) ([6b34634](https://github.com/cameronsjo/bosun/commit/6b3463426ef6ae82b8baa713ab8769469ea54698))

## [0.49.4](https://github.com/cameronsjo/bosun/compare/v0.49.3...v0.49.4) (2026-11-25)


### Bug Fixes

* **reconcile:** a dry run persists no deploy state ([#857](https://github.com/cameronsjo/bosun/issues/857)) ([c9da66d](https://github.com/cameronsjo/bosun/commit/c9da66da78d150d0ecb7932db314d0315a04f41b))

## [0.49.3](https://github.com/cameronsjo/bosun/compare/v0.49.2...v0.49.3) (2026-11-25)


### Bug Fixes

* **daemon:** stop holding reconcileMu across drift-check I/O ([#852](https://github.com/cameronsjo/bosun/issues/852)) ([4201b60](https://github.com/cameronsjo/bosun/commit/4201b6064bca52562bba767882388c7976a07f9d))

## [0.49.2](https://github.com/cameronsjo/bosun/compare/v0.49.1...v0.49.2) (2026-11-25)


### Bug Fixes

* **docker:** report container CPU on cgroup v2 and survive counter resets ([#845](https://github.com/cameronsjo/bosun/issues/845)) ([7c0068d](https://github.com/cameronsjo/bosun/commit/7c0068d8efa314ad63b0d0f4bb13fd568ff04852))

## [0.49.1](https://github.com/cameronsjo/bosun/compare/v0.49.0...v0.49.1) (2026-11-25)


### Bug Fixes

* **reconcile:** treat registry ports as part of the host in image drift ([#846](https://github.com/cameronsjo/bosun/issues/846)) ([f37b527](https://github.com/cameronsjo/bosun/commit/f37b5270f443364460e27b50fa7835a941c9411d))

## [0.49.0](https://github.com/cameronsjo/bosun/compare/v0.48.0...v0.49.0) (2026-11-25)


### ⚠ BREAKING CHANGES

* **webhook:** a deployment whose webhook secret is the literal change-me now gets 403 on every webhook trigger unless BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true. A deployment that sets WEBHOOK_SECRET and GITHUB_WEBHOOK_SECRET to different values now gets 403 on every webhook trigger; set one of them, or both to the same value. On the receiver, a generic /webhook request whose X-Signature is invalid is now rejected even when X-Hub-Signature-256 is valid. Upgrade the daemon and the bosun webhook receiver together: a receiver built before this change does not read the daemon's secret-conflict flag.

### Bug Fixes

* **webhook:** resolve the webhook secret and generic signature header one way on daemon and receiver ([#833](https://github.com/cameronsjo/bosun/issues/833)) ([cf2e510](https://github.com/cameronsjo/bosun/commit/cf2e5109be970fa06a1cc40cdef75aedfbab81fe))

## [0.48.0](https://github.com/cameronsjo/bosun/compare/v0.47.14...v0.48.0) (2026-11-25)


### ⚠ BREAKING CHANGES

* **reconcile:** templates that call env, expandenv, or getHostByName fail to parse. Replace the earlier documented pattern     {{- $secrets := fromJson (env "SOPS_SECRETS") -}} and references such as $secrets.apps.myapp.db_password with the data context, for example {{ .apps.myapp.db_password }}.

### Bug Fixes

* **reconcile:** remove env and network functions from template Sprig map ([#841](https://github.com/cameronsjo/bosun/issues/841)) ([57153dd](https://github.com/cameronsjo/bosun/commit/57153dddc22744a8de34d4f543ced7d767329f2b))

## [0.47.14](https://github.com/cameronsjo/bosun/compare/v0.47.13...v0.47.14) (2026-11-25)


### Bug Fixes

* **manifest:** bound template include depth and contain template and chart names ([#836](https://github.com/cameronsjo/bosun/issues/836)) ([db661e8](https://github.com/cameronsjo/bosun/commit/db661e86d84dbeb125b1582fbf7093c6d9794aae))

## [0.47.13](https://github.com/cameronsjo/bosun/compare/v0.47.12...v0.47.13) (2026-11-25)


### Bug Fixes

* **reconcile:** fail fast on permanent remote extract errors and clean deploy targets ([#821](https://github.com/cameronsjo/bosun/issues/821)) ([f9335aa](https://github.com/cameronsjo/bosun/commit/f9335aaabdeb42aecfdc5ca9ff6d722d692833d4))

## [0.47.12](https://github.com/cameronsjo/bosun/compare/v0.47.11...v0.47.12) (2026-11-25)


### Bug Fixes

* **manifest:** provision diamonds, .yaml loading, name containment; ports label parsing ([#829](https://github.com/cameronsjo/bosun/issues/829)) ([66cde8e](https://github.com/cameronsjo/bosun/commit/66cde8e59e03727f79b71d90802aca24a2b99e1b))

## [0.47.11](https://github.com/cameronsjo/bosun/compare/v0.47.10...v0.47.11) (2026-11-25)


### Bug Fixes

* **snapshot,cmd:** confine restore sources and wire snapshot lifecycle ([#823](https://github.com/cameronsjo/bosun/issues/823)) ([2fbc968](https://github.com/cameronsjo/bosun/commit/2fbc968be2889785e04a50e91609cd734ba56f62))

## [0.47.10](https://github.com/cameronsjo/bosun/compare/v0.47.9...v0.47.10) (2026-11-25)


### Bug Fixes

* **daemon:** refuse oversized webhook bodies with 413 instead of truncating ([#822](https://github.com/cameronsjo/bosun/issues/822)) ([dd47a65](https://github.com/cameronsjo/bosun/commit/dd47a655f005801839ad235b345733536f858df4))

## [0.47.9](https://github.com/cameronsjo/bosun/compare/v0.47.8...v0.47.9) (2026-11-25)


### Bug Fixes

* **manifest:** DeepMerge preserves endpoint maps, merges list env/labels, never aliases base ([#820](https://github.com/cameronsjo/bosun/issues/820)) ([d7b53f5](https://github.com/cameronsjo/bosun/commit/d7b53f542d7130bf65a0276419c994af9b8bf6b4))

## [0.47.8](https://github.com/cameronsjo/bosun/compare/v0.47.7...v0.47.8) (2026-10-24)


### Bug Fixes

* **config:** resolve alert gates independently ([842fda7](https://github.com/cameronsjo/bosun/commit/842fda7a511b10008f618b25b2a978d47813c0e8))

## [0.47.7](https://github.com/cameronsjo/bosun/compare/v0.47.6...v0.47.7) (2026-10-24)


### Bug Fixes

* **docs:** make the &lt;no value&gt; hook example portable and fail-closed ([ef683a2](https://github.com/cameronsjo/bosun/commit/ef683a2e6e54d9d8198c47e1c0c359c3dfdc7bb3))
* **reconcile:** pre-deploy hook follow-ups from [#757](https://github.com/cameronsjo/bosun/issues/757) review ([fce653a](https://github.com/cameronsjo/bosun/commit/fce653a8f24b08bf7bae8fe92eea2c9b7184e251))
* **reconcile:** pre-deploy hook follow-ups from [#757](https://github.com/cameronsjo/bosun/issues/757) review ([50fddcd](https://github.com/cameronsjo/bosun/commit/50fddcde70259f8d1ce913fd828c9d7d9eb28725))

## [0.47.6](https://github.com/cameronsjo/bosun/compare/v0.47.5...v0.47.6) (2026-10-24)


### Bug Fixes

* **reconcile:** warn when a service sits on a floating image tag ([0b3a864](https://github.com/cameronsjo/bosun/commit/0b3a8648b72fb69860e23ad802d645e02a806a80))

## [0.47.5](https://github.com/cameronsjo/bosun/compare/v0.47.4...v0.47.5) (2026-10-24)


### Bug Fixes

* **reconcile:** do not take the alerter method value before the nil guard ([a516814](https://github.com/cameronsjo/bosun/commit/a516814855c83cc2214a5b499c3cbeee6e3b5616))
* **reconcile:** send a recovery alert after an interruption alert ([28041b6](https://github.com/cameronsjo/bosun/commit/28041b6ddff6b6b17a62c6d9a3b0017a5be88b5a))

## [0.47.4](https://github.com/cameronsjo/bosun/compare/v0.47.3...v0.47.4) (2026-10-24)


### Bug Fixes

* **reconcile:** carry host-key remediation through deploy errors ([5510a21](https://github.com/cameronsjo/bosun/commit/5510a21579605c76f91e798ebe4949cbd33d4614))
* **reconcile:** name the known_hosts file bosun reads in host-key errors ([63b77c2](https://github.com/cameronsjo/bosun/commit/63b77c2b88c0c4f53bdfd1aee2a00683dcb28503))
* **reconcile:** name the known_hosts file bosun reads in host-key errors ([6c3ee80](https://github.com/cameronsjo/bosun/commit/6c3ee80f23a2acd115adb6882fbc4b3772c97756))

## [0.47.3](https://github.com/cameronsjo/bosun/compare/v0.47.2...v0.47.3) (2026-10-24)


### Bug Fixes

* **webhook:** /webhook/manual accepts only force, source, and nonce, and refuses bodies a webhook endpoint already handled ([016d5c6](https://github.com/cameronsjo/bosun/commit/016d5c60dfc5d22efc19832a2c898af589bb5a5b))
* **webhook:** /webhook/manual accepts only force, source, and nonce, and refuses bodies a webhook endpoint already handled ([a7a5300](https://github.com/cameronsjo/bosun/commit/a7a5300255ac243315ead3756032320862ab97dd))
* **webhook:** a repeated non-empty body to the generic /webhook within an hour is now ignored; send an empty body, vary it, or use /webhook/manual with a nonce ([016d5c6](https://github.com/cameronsjo/bosun/commit/016d5c60dfc5d22efc19832a2c898af589bb5a5b))
* **webhook:** a repeated non-empty body to the generic /webhook within an hour is now ignored; send an empty body, vary it, or use /webhook/manual with a nonce ([a7a5300](https://github.com/cameronsjo/bosun/commit/a7a5300255ac243315ead3756032320862ab97dd))
* **webhook:** ignore branch-delete pushes and drop replayed deliveries ([016d5c6](https://github.com/cameronsjo/bosun/commit/016d5c60dfc5d22efc19832a2c898af589bb5a5b))
* **webhook:** ignore branch-delete pushes and drop replayed deliveries ([a7a5300](https://github.com/cameronsjo/bosun/commit/a7a5300255ac243315ead3756032320862ab97dd))

## [0.47.2](https://github.com/cameronsjo/bosun/compare/v0.47.1...v0.47.2) (2026-10-24)


### Bug Fixes

* **upgrade:** mount named-volume known_hosts in the shadow compose files ([211198a](https://github.com/cameronsjo/bosun/commit/211198af44a8235f9cce7298e376de19e92384fe))

## [0.47.1](https://github.com/cameronsjo/bosun/compare/v0.47.0...v0.47.1) (2026-10-24)


### Bug Fixes

* **reconcile:** bound every rollback by the cap plus the grace ([6ce7c2a](https://github.com/cameronsjo/bosun/commit/6ce7c2ad40bcc0f7519d188855a033ae97081892))
* **reconcile:** give each compose file its own deadline ([02252ce](https://github.com/cameronsjo/bosun/commit/02252ce4fb67af291635292496a000ad5728251f))

## [0.47.0](https://github.com/cameronsjo/bosun/compare/v0.46.4...v0.47.0) (2026-10-24)


### Features

* **reconcile:** add compose_ignore for unmanaged compose-directory entries ([6809993](https://github.com/cameronsjo/bosun/commit/680999380f7f50c89c5fc92408f16b2e849aa38c))


### Bug Fixes

* **reconcile:** keep BOSUN_TARGETS compose_ignore across reloads; warn on ignored compose files ([c00450b](https://github.com/cameronsjo/bosun/commit/c00450b143e215b9d28b3e105ae700e1d921824e))

## [0.46.4](https://github.com/cameronsjo/bosun/compare/v0.46.3...v0.46.4) (2026-10-24)


### Bug Fixes

* **upgrade:** let the canary and the image pass the 0.45.0 lock and SSH trust checks ([7215185](https://github.com/cameronsjo/bosun/commit/721518544a8375a6db29f12c064f2e12f3ad1b9c))

## [0.46.3](https://github.com/cameronsjo/bosun/compare/v0.46.2...v0.46.3) (2026-10-24)


### Bug Fixes

* **webhook:** filter receiver provider pushes on the tracked branch ([b9c4f6b](https://github.com/cameronsjo/bosun/commit/b9c4f6bf0c6ad002ae7872c6b5d59941998d8fa1))
* **webhook:** filter receiver provider pushes on the tracked branch ([3f476d8](https://github.com/cameronsjo/bosun/commit/3f476d893a95a628dadc7804afc2ff4abe3f52f1)), closes [#740](https://github.com/cameronsjo/bosun/issues/740)

## [0.46.2](https://github.com/cameronsjo/bosun/compare/v0.46.1...v0.46.2) (2026-10-24)


### Bug Fixes

* **webhook:** apply the generic branch filter in the standalone receiver ([918dc30](https://github.com/cameronsjo/bosun/commit/918dc3098c9fb981c456b86427dbcf027ccf6f70))
* **webhook:** ignore generic webhook pushes to untracked branches ([37568e3](https://github.com/cameronsjo/bosun/commit/37568e3b62c06f2ae558ef48d2ccb96cd8c1c083))

## [0.46.1](https://github.com/cameronsjo/bosun/compare/v0.46.0...v0.46.1) (2026-10-24)


### Bug Fixes

* **reconcile:** skip orphan pass when a compose file failed without rollback ([1b55c76](https://github.com/cameronsjo/bosun/commit/1b55c76555323b55cd04e2eb06ba5c1664a7e1dc))
* **reconcile:** skip orphan pass when a compose file failed without rollback ([043060d](https://github.com/cameronsjo/bosun/commit/043060d407e2c1187c60962582b14fb212da9b79))

## [0.46.0](https://github.com/cameronsjo/bosun/compare/v0.45.4...v0.46.0) (2026-10-24)


### Features

* **reconcile:** run compose up only on compose files that changed ([51023be](https://github.com/cameronsjo/bosun/commit/51023be638f9ed9aea9b6180248af6fce007c7fc))


### Bug Fixes

* **reconcile:** catch host-deleted unmanaged compose entries ([cf60d02](https://github.com/cameronsjo/bosun/commit/cf60d02cb36c894c80544ce151f6f39cfa65ffe8)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)
* **reconcile:** fail closed on unmanaged compose-directory entries ([1097d55](https://github.com/cameronsjo/bosun/commit/1097d55fa23dfcbfe2e1b6f11546c01ff08ccc0a)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)
* **reconcile:** fail safe on untracked compose inputs (review round 1) ([6cd3ae6](https://github.com/cameronsjo/bosun/commit/6cd3ae64bc6b8361077acf7b1f95ce500511f4e2)), closes [#726](https://github.com/cameronsjo/bosun/issues/726)

## [0.45.4](https://github.com/cameronsjo/bosun/compare/v0.45.3...v0.45.4) (2026-10-24)


### Bug Fixes

* **reconcile:** require Compose label ownership before the restart breaker stops a container ([087e904](https://github.com/cameronsjo/bosun/commit/087e904263601e4e67963aa2dd8d3f812f4483ec))

## [0.45.3](https://github.com/cameronsjo/bosun/compare/v0.45.2...v0.45.3) (2026-10-24)


### Bug Fixes

* **reconcile:** keep crash-loop detail, honor tripped breaker, share presence rule ([4941f70](https://github.com/cameronsjo/bosun/commit/4941f701d5d8f8992d3785d1b9fb89addf59c6b9))
* **reconcile:** treat a crash-looping container as present, not missing ([f6ea449](https://github.com/cameronsjo/bosun/commit/f6ea4497ffa1eaac7960fab0a63566d74475b1af))
* **reconcile:** treat a crash-looping container as present, not missing ([e3c3058](https://github.com/cameronsjo/bosun/commit/e3c3058592c32dc4be84baf6fee14ca8a0c2c947))

## [0.45.2](https://github.com/cameronsjo/bosun/compare/v0.45.1...v0.45.2) (2026-10-15)


### Bug Fixes

* correct the SSH trust spec delta and restart-breaker scope reports ([#719](https://github.com/cameronsjo/bosun/issues/719)) ([#720](https://github.com/cameronsjo/bosun/issues/720)) ([ac00108](https://github.com/cameronsjo/bosun/commit/ac00108b893ada0929bfcc7805e6ced4c6db1e9a))

## [0.45.1](https://github.com/cameronsjo/bosun/compare/v0.45.0...v0.45.1) (2026-10-15)


### Bug Fixes

* **reconcile:** report unresolved restart scope posture ([7fb1c42](https://github.com/cameronsjo/bosun/commit/7fb1c42f4c8e498676599553fca8c60beb03ae0d))
* **reconcile:** restore restart posture diagnostics after proof ([bde612f](https://github.com/cameronsjo/bosun/commit/bde612f18a605044e1d42928a7044ab7b04e17d9))
* **reconcile:** skip restart breaker with unresolved scope ([ce53fc3](https://github.com/cameronsjo/bosun/commit/ce53fc300acd01da120126b4147f9fbdb7350659))

## [0.45.0](https://github.com/cameronsjo/bosun/compare/v0.44.5...v0.45.0) (2026-10-15)


### ⚠ BREAKING CHANGES

* **reconcile:** SSH Git now refuses missing trust files and deploy SSH no longer accepts unpinned first-contact keys. Before upgrading, provision a persistent known_hosts file inside Bosun at /config/known_hosts, or set BOSUN_SSH_KNOWN_HOSTS to its mounted path. Include the Git and deploy hosts; copy any previously verified deploy-host entries from the container's ~/.ssh/known_hosts into this file before recreating the container. Git does not read ~/.ssh/known_hosts. Collect new candidate keys with `ssh-keyscan -p 22 HOST > known_hosts.candidate`, inspect them with `ssh-keygen -lf known_hosts.candidate`, and verify each retained SHA256 fingerprint against the host console or administrator through an independent trusted channel before installing the entries. ssh-keyscan alone does not authenticate a host. Deploys without a Bosun trust file still use strict OpenSSH default stores; container-only pins must be persisted.

### Bug Fixes

* **reconcile:** document SSH trust upgrade requirements ([41c7e38](https://github.com/cameronsjo/bosun/commit/41c7e38918157991ed201dc20410dd2e78683d1d))

## [0.44.5](https://github.com/cameronsjo/bosun/compare/v0.44.4...v0.44.5) (2026-10-15)


### Bug Fixes

* **ingress:** authorize credential reads and harden trigger output ([a5bef2b](https://github.com/cameronsjo/bosun/commit/a5bef2b0e4a316eb72fa007beac16d67f1f427bf))
* **ingress:** authorize secret reads and reject unsigned receiver triggers ([d74c648](https://github.com/cameronsjo/bosun/commit/d74c648d003e184be856fc89909f66a137c79690))
* **ingress:** restore controls after observed negative-control failures ([27204fb](https://github.com/cameronsjo/bosun/commit/27204fb2bed63b2999a4b634c3226e78baa66776))
* **ingress:** restore ref diagnostics after verified sink regression ([35953a9](https://github.com/cameronsjo/bosun/commit/35953a9906d7bbc6687f70bd542630bead7a1044))
* **ingress:** sanitize daemon ref diagnostics and API trigger sources ([b8f2fa5](https://github.com/cameronsjo/bosun/commit/b8f2fa58b80e29592e0045b39fa05924a660a2bb))

## [0.44.4](https://github.com/cameronsjo/bosun/compare/v0.44.3...v0.44.4) (2026-10-14)


### Bug Fixes

* **scripts:** signal rollback drill image version drift ([8c4fb30](https://github.com/cameronsjo/bosun/commit/8c4fb305096d7e9f3fea108fcd640f18a5cbf149))

## [0.44.3](https://github.com/cameronsjo/bosun/compare/v0.44.2...v0.44.3) (2026-10-14)


### Bug Fixes

* **daemon:** fan drift and health checks across deployment targets ([9c770bc](https://github.com/cameronsjo/bosun/commit/9c770bce21dffc0cd18bd9510c83229d796e4f92))

## [0.44.2](https://github.com/cameronsjo/bosun/compare/v0.44.1...v0.44.2) (2026-10-14)


### Bug Fixes

* **deps:** pin Bosun's direct HTTPS downgrade refusal ([05c3b26](https://github.com/cameronsjo/bosun/commit/05c3b26631c09ca9f79141e2444445902b9205ba))
* **deps:** retain redirect security checks with updated Go dependencies ([1617934](https://github.com/cameronsjo/bosun/commit/1617934f67e17fc4c4bc7949922cc3decbbd59dd))

## [0.44.1](https://github.com/cameronsjo/bosun/compare/v0.44.0...v0.44.1) (2026-10-14)


### Bug Fixes

* **validate:** isolate full dry-run deploy state ([facb319](https://github.com/cameronsjo/bosun/commit/facb319f23e21a7c04ef9cde3133924dd96c79c6))
* **validate:** isolate full dry-run deploy state ([41a1aa0](https://github.com/cameronsjo/bosun/commit/41a1aa0c5333e13be044f0388e3cc67803ca2bf2))

## [0.44.0](https://github.com/cameronsjo/bosun/compare/v0.43.1...v0.44.0) (2026-10-05)


### Features

* **scripts:** add the rollback drill harness and close the canary plan ([#689](https://github.com/cameronsjo/bosun/issues/689)) ([974e784](https://github.com/cameronsjo/bosun/commit/974e784ef56e4e08eab48e4e0fc1244d821feeb3))

## [0.43.1](https://github.com/cameronsjo/bosun/compare/v0.43.0...v0.43.1) (2026-09-20)


### Bug Fixes

* **canary:** tmpfs the lock dir so the shadow render can take its lock ([#686](https://github.com/cameronsjo/bosun/issues/686)) ([60ff188](https://github.com/cameronsjo/bosun/commit/60ff1885b77b00f88d7a18ebbdaa314a4ab15880))

## [0.43.0](https://github.com/cameronsjo/bosun/compare/v0.42.3...v0.43.0) (2026-09-20)


### Features

* **reconcile:** match the daemon's config and add --no-alerts ([#677](https://github.com/cameronsjo/bosun/issues/677)) ([93c439c](https://github.com/cameronsjo/bosun/commit/93c439c6b1da96316a3812589bf6fab9b1eb7c29))
* **scripts:** upgrade bosun through a shadow render and watched cutover ([#672](https://github.com/cameronsjo/bosun/issues/672)) ([7e1e1a7](https://github.com/cameronsjo/bosun/commit/7e1e1a782b8b3c3cbe1899d3d28c9d636bdfc71d))


### Bug Fixes

* **reconcile:** say when a run renders without secrets ([#681](https://github.com/cameronsjo/bosun/issues/681)) ([f8fe39a](https://github.com/cameronsjo/bosun/commit/f8fe39abd29dfdfd5f3e9710f12beff8cb254f99))
* **scripts:** harden the canary after the Task 6 security review ([#678](https://github.com/cameronsjo/bosun/issues/678)) ([07635a4](https://github.com/cameronsjo/bosun/commit/07635a4fc55d2a691760a0fc1def523a071694cd))

## [0.42.3](https://github.com/cameronsjo/bosun/compare/v0.42.2...v0.42.3) (2026-09-08)


### Bug Fixes

* **scripts:** derive the expected version instead of pinning it ([#661](https://github.com/cameronsjo/bosun/issues/661)) ([4e4e4e5](https://github.com/cameronsjo/bosun/commit/4e4e4e54464818e8229c309b5ff62c55e6680e0b))

## [0.42.2](https://github.com/cameronsjo/bosun/compare/v0.42.1...v0.42.2) (2026-09-08)


### Bug Fixes

* **reconcile:** enforce git network timeouts and make failure alerts retractable ([#656](https://github.com/cameronsjo/bosun/issues/656)) ([1e2c602](https://github.com/cameronsjo/bosun/commit/1e2c602c2df47d67929c0699387035bcdb15e051))
* **reconcile:** reject unsafe target sets ([#639](https://github.com/cameronsjo/bosun/issues/639)) ([0a9f5d4](https://github.com/cameronsjo/bosun/commit/0a9f5d4ac885de5ff617a113a9801edea47ef67b))

## [0.42.1](https://github.com/cameronsjo/bosun/compare/v0.42.0...v0.42.1) (2026-08-29)


### Bug Fixes

* **reconcile:** ground FUSE hook fallback behavior ([#634](https://github.com/cameronsjo/bosun/issues/634)) ([aaa182a](https://github.com/cameronsjo/bosun/commit/aaa182ac47f38222f0cc6f946c75b70351e7ed30))

## [0.42.0](https://github.com/cameronsjo/bosun/compare/v0.41.0...v0.42.0) (2026-08-28)


### Features

* **reconcile:** distinguish interrupted attempts ([#626](https://github.com/cameronsjo/bosun/issues/626)) ([5e4e517](https://github.com/cameronsjo/bosun/commit/5e4e5177cbc76681c5aff5ae18c9aed0b2df621f))

## [0.41.0](https://github.com/cameronsjo/bosun/compare/v0.40.7...v0.41.0) (2026-08-26)


### Features

* **update:** verify self-update release checksums ([#607](https://github.com/cameronsjo/bosun/issues/607)) ([4f6e2d8](https://github.com/cameronsjo/bosun/commit/4f6e2d85331c466f5302278636cb2382bfdcb758))


### Bug Fixes

* **fileutil:** reject blocking special files ([#605](https://github.com/cameronsjo/bosun/issues/605)) ([c1340fc](https://github.com/cameronsjo/bosun/commit/c1340fcff569b76749ab8d20784da98e27a2cb04))
* **manifest:** synchronize template cache ([#606](https://github.com/cameronsjo/bosun/issues/606)) ([ab11496](https://github.com/cameronsjo/bosun/commit/ab11496c42e4007c962f8c50a988356c9ece7a19))
* **preflight:** reject unusable SSH key paths ([#601](https://github.com/cameronsjo/bosun/issues/601)) ([bc73ee2](https://github.com/cameronsjo/bosun/commit/bc73ee27041715afcc89c9bfec505018daef3adf))
* **update:** propagate cancellation and command failures ([#602](https://github.com/cameronsjo/bosun/issues/602)) ([1f80dae](https://github.com/cameronsjo/bosun/commit/1f80dae94148ddae82793207ce6be169cb596acf))

## [0.40.7](https://github.com/cameronsjo/bosun/compare/v0.40.6...v0.40.7) (2026-08-26)


### Bug Fixes

* **alert:** bound Twilio error responses ([a1c796b](https://github.com/cameronsjo/bosun/commit/a1c796bd53be33bc67cb343e5a6590f66f60e131))
* **ci:** recover releases after invalid app credentials ([7390404](https://github.com/cameronsjo/bosun/commit/7390404e357165c62868fb85056a7ffac4c5c7ad))
* **dev:** harden agent disk guard limits ([c5c69e4](https://github.com/cameronsjo/bosun/commit/c5c69e4b399721fb3a3a9ef702b181438a4be378))
* **fileutil:** bound equal-hash comparisons ([6de24f5](https://github.com/cameronsjo/bosun/commit/6de24f596aca30aa60c802f0564638a086dee6c2))
* **lock:** preserve lock inode across releases ([a012e2c](https://github.com/cameronsjo/bosun/commit/a012e2caaa7699d22b62b22298b14f7671536e18))
* **log:** preserve configured writers in daemon mode ([2536faa](https://github.com/cameronsjo/bosun/commit/2536faafbb92eeecdb8ee629b46ccacc1f88d6e1))
* **sentry:** synchronize lifecycle state ([eef5a5f](https://github.com/cameronsjo/bosun/commit/eef5a5fa9b89126ef01b32645a29e61a24f6bf11))
* **snapshot:** preserve rollback failure causes ([99211eb](https://github.com/cameronsjo/bosun/commit/99211ebbc025dfe54190759a3b576ad5315217f7))
* **telemetry:** validate OTLP endpoint URLs ([cbb4388](https://github.com/cameronsjo/bosun/commit/cbb4388fe3f584915633fed881f1613e6cb1093d))
* **tunnel:** make hostname cache race-safe ([fea5f05](https://github.com/cameronsjo/bosun/commit/fea5f0593bba4877921146c570bbfb70739c012d))

## [0.40.6](https://github.com/cameronsjo/bosun/compare/v0.40.5...v0.40.6) (2026-08-26)


### Bug Fixes

* **cmd:** stabilize compose service completions ([db406fb](https://github.com/cameronsjo/bosun/commit/db406fba78a6021a3514e07ad69cabef949d9a16))
* **daemon:** bound public health responses ([110b863](https://github.com/cameronsjo/bosun/commit/110b863d41f6883e120bacb90a39f272dcc151fb))
* **daemon:** preserve client response read errors ([d1acaaf](https://github.com/cameronsjo/bosun/commit/d1acaaf4db148e539a237dfc7eb9492ed7dae462))
* **update:** handle development version checks safely ([27efc3a](https://github.com/cameronsjo/bosun/commit/27efc3a8aab3e4f102d45b30bbb77c5f52b8d8a3))

## [0.40.5](https://github.com/cameronsjo/bosun/compare/v0.40.4...v0.40.5) (2026-08-26)


### Bug Fixes

* **docker:** make response reads cancellation-safe ([#579](https://github.com/cameronsjo/bosun/issues/579)) ([c97290f](https://github.com/cameronsjo/bosun/commit/c97290fe7e69f2942ba50ac35f4c852a42c747f6))

## [0.40.4](https://github.com/cameronsjo/bosun/compare/v0.40.3...v0.40.4) (2026-08-26)


### Bug Fixes

* **cmd:** preserve alert test error semantics ([#575](https://github.com/cameronsjo/bosun/issues/575)) ([273d92b](https://github.com/cameronsjo/bosun/commit/273d92b6577dea0447279ee245ff636b6f61bd19))
* **reconcile:** defer backup retention until success ([3adad60](https://github.com/cameronsjo/bosun/commit/3adad60ddf85bbcc11f3bcdc823bab9c386151ee))
* **reconcile:** make local sync cancellation-safe ([#572](https://github.com/cameronsjo/bosun/issues/572)) ([3465a0e](https://github.com/cameronsjo/bosun/commit/3465a0e69820616389d6dc66ac89c8d9dd70e6c4))
* **reconcile:** validate mounted secrets before startup ([#574](https://github.com/cameronsjo/bosun/issues/574)) ([28994fb](https://github.com/cameronsjo/bosun/commit/28994fb65a5df9979b283dd84fc42ca0902aa6da))

## [0.40.3](https://github.com/cameronsjo/bosun/compare/v0.40.2...v0.40.3) (2026-08-24)


### Bug Fixes

* **container:** persist writable deploy state ([e446b56](https://github.com/cameronsjo/bosun/commit/e446b56124a67a77b7fa7c86db8c4748891f6078)), refs [#478](https://github.com/cameronsjo/bosun/issues/478)
* **fileutil:** reject recursive copy destinations ([31b1599](https://github.com/cameronsjo/bosun/commit/31b15993fc993fb01f2c29a14a41ccf9fd8661af)), refs [#435](https://github.com/cameronsjo/bosun/issues/435)

## [0.40.2](https://github.com/cameronsjo/bosun/compare/v0.40.1...v0.40.2) (2026-08-24)


### Bug Fixes

* **cli:** honor cancellation in setup and diagnostics ([7460c47](https://github.com/cameronsjo/bosun/commit/7460c47a72adcaf5cc99a65c2c81a7a67e8449e9))
* **daemon:** bound client error responses ([e56a650](https://github.com/cameronsjo/bosun/commit/e56a650c084d8b291c7aaf225ffc641f2ddeb9d1))
* **fileutil:** track created deploy directories ([f6ed4a3](https://github.com/cameronsjo/bosun/commit/f6ed4a34d76b067d9dae7748d6a78fbdbdbc378f))
* **reconcile:** clear stale state on path skip ([40547ab](https://github.com/cameronsjo/bosun/commit/40547ab091ed143bd5fda4184620d7c16194edf6)), closes [#361](https://github.com/cameronsjo/bosun/issues/361)
* **reconcile:** deliver alerts after cancellation ([70d9df4](https://github.com/cameronsjo/bosun/commit/70d9df436ef4253d764e2afaab06b6acd17195fc)), refs [#242](https://github.com/cameronsjo/bosun/issues/242)
* **reconcile:** harden local rollback extraction ([537a5e3](https://github.com/cameronsjo/bosun/commit/537a5e30dbc959f05aa8fb0ca9c1488100917093)), closes [#449](https://github.com/cameronsjo/bosun/issues/449)
* **reconcile:** reject colliding target state files ([66ef6a7](https://github.com/cameronsjo/bosun/commit/66ef6a70dd1e8cce4bafe68fdc6a4c4e7b588531)), closes [#260](https://github.com/cameronsjo/bosun/issues/260)
* **reconcile:** skip empty remote backups ([74c7268](https://github.com/cameronsjo/bosun/commit/74c7268241bf8bc6ed2074712039ebf492ebe53f)), closes [#459](https://github.com/cameronsjo/bosun/issues/459)


### Performance Improvements

* **fileutil:** batch destination directory syncs ([41a06ee](https://github.com/cameronsjo/bosun/commit/41a06eed3da9697ad1cb91daf65974d4bb6f1890)), closes [#414](https://github.com/cameronsjo/bosun/issues/414)

## [0.40.1](https://github.com/cameronsjo/bosun/compare/v0.40.0...v0.40.1) (2026-08-24)


### Bug Fixes

* **daemon:** authorize Unix socket peer UIDs ([c8f6ea0](https://github.com/cameronsjo/bosun/commit/c8f6ea0bdaf730d123576ab0fe4df3553bda656d))
* **daemon:** bound drift self-heal attempts ([eb7e630](https://github.com/cameronsjo/bosun/commit/eb7e63045515f2237a7dae3ba02d15afe81ec977))
* **daemon:** close socket cleanup race ([f6eddda](https://github.com/cameronsjo/bosun/commit/f6eddda06346c473ca404328ff04c96aa331fb14))
* **daemon:** pin socket ownership identity ([66f35cd](https://github.com/cameronsjo/bosun/commit/66f35cda2ef13c57eb6514adfcbae4dc4ffd2d90))
* **daemon:** preserve trigger lifecycle correlation ([9916b22](https://github.com/cameronsjo/bosun/commit/9916b227a84b29e75efa5a454144e424a9a72f91))
* **daemon:** publish Unix socket at configured mode ([e112aaa](https://github.com/cameronsjo/bosun/commit/e112aaa258c0c9d21b222a15bb4a00cb2edc6112))
* **daemon:** serialize drift self-heal admission ([dd3511d](https://github.com/cameronsjo/bosun/commit/dd3511d1e86b52b5d196e60e9b788af65e7610e4))
* **daemon:** track trigger reconciles through shutdown ([321d0ba](https://github.com/cameronsjo/bosun/commit/321d0ba284594b3469a450ba25908be1a32a6868))
* **reconcile:** bound hook mismatch diagnostics ([fe187fb](https://github.com/cameronsjo/bosun/commit/fe187fb8288cbb09a15c4ff7d319e34b81a164c3))
* **reconcile:** cancel compose process groups ([8d1661f](https://github.com/cameronsjo/bosun/commit/8d1661fb0a47cdae3f8f4eae00c620a8482a5154))
* **reconcile:** cancel compose work gracefully ([06d7360](https://github.com/cameronsjo/bosun/commit/06d7360c9b245a620ffe5e4daf49d234673d23f5))
* **reconcile:** close staging evidence race gaps ([3d4190d](https://github.com/cameronsjo/bosun/commit/3d4190dc29a7abfe84f2cf69e6717df11e1794d2))
* **reconcile:** preserve failed staging evidence ([1ad8e29](https://github.com/cameronsjo/bosun/commit/1ad8e294efebfc4024801aacf9749984d5035c04))
* **reconcile:** preserve hook reload ownership ([eb90dd6](https://github.com/cameronsjo/bosun/commit/eb90dd6c7ca85a12dca3d5a13aec0757ab08e760))
* **reconcile:** preserve hook reload snapshots ([24d511b](https://github.com/cameronsjo/bosun/commit/24d511be0c46118d333baad23aa7ca0202d76918))
* **reconcile:** report zero matched hook files ([de4142a](https://github.com/cameronsjo/bosun/commit/de4142a59b40c2a6b885f98ecc620f2636c9e473))
* **reconcile:** surface unmatched hook patterns ([323f0aa](https://github.com/cameronsjo/bosun/commit/323f0aa033fdd53ba13afecf402aec6a1ebe4c4a))
* **reconcile:** verify remote archives before promotion ([131699b](https://github.com/cameronsjo/bosun/commit/131699b9525cd09a1bd5f2e04647ae4aeea3084c)), closes [#252](https://github.com/cameronsjo/bosun/issues/252)

## [0.40.0](https://github.com/cameronsjo/bosun/compare/v0.39.14...v0.40.0) (2026-08-23)


### Features

* **reconcile:** add authenticated HTTPS Git sync ([#538](https://github.com/cameronsjo/bosun/issues/538)) ([596183c](https://github.com/cameronsjo/bosun/commit/596183ccbf83dabfcc5792e74560705e6a6158ce))


### Bug Fixes

* **reconcile:** require stable identity before restart resolution ([#537](https://github.com/cameronsjo/bosun/issues/537)) ([b7a75dd](https://github.com/cameronsjo/bosun/commit/b7a75dd2473d78d7266c58287fe03c5c1a8fb274))

## [0.39.14](https://github.com/cameronsjo/bosun/compare/v0.39.13...v0.39.14) (2026-08-23)


### Bug Fixes

* **daemon:** preserve coalesced trigger metadata ([#532](https://github.com/cameronsjo/bosun/issues/532)) ([2ab2925](https://github.com/cameronsjo/bosun/commit/2ab2925a6a9b2b1334a6c697e9309537ba9d83fb))
* **reconcile:** handle shallow diff history ([#531](https://github.com/cameronsjo/bosun/issues/531)) ([ffb1081](https://github.com/cameronsjo/bosun/commit/ffb10819b4b082a38b31d84ab01f1b3de08d8dea))
* **reconcile:** preserve slow restart baselines ([#533](https://github.com/cameronsjo/bosun/issues/533)) ([5deaad2](https://github.com/cameronsjo/bosun/commit/5deaad2266fdac22d1215f66211322a6848b2bc8))

## [0.39.13](https://github.com/cameronsjo/bosun/compare/v0.39.12...v0.39.13) (2026-08-23)


### Bug Fixes

* **reconcile:** preserve post-write hook tracking ([#529](https://github.com/cameronsjo/bosun/issues/529)) ([09b84cd](https://github.com/cameronsjo/bosun/commit/09b84cd2d0cf696f7172c07ba45b645dabe00cf5))
* **reconcile:** reject colliding target resources ([#528](https://github.com/cameronsjo/bosun/issues/528)) ([ccc7d6d](https://github.com/cameronsjo/bosun/commit/ccc7d6d7858721fb9686d22d3a90aa9270b22470))
* **reconcile:** skip failed files in orphan pass ([#527](https://github.com/cameronsjo/bosun/issues/527)) ([2da5e66](https://github.com/cameronsjo/bosun/commit/2da5e669d81a676d55b6996a7bd7e5422b221271))

## [0.39.12](https://github.com/cameronsjo/bosun/compare/v0.39.11...v0.39.12) (2026-08-23)


### Bug Fixes

* **alert:** bound provider payload content ([#525](https://github.com/cameronsjo/bosun/issues/525)) ([04d5610](https://github.com/cameronsjo/bosun/commit/04d5610815976b4ebbf67243b5b424b55576acca))
* **config:** support target path overrides in YAML ([#526](https://github.com/cameronsjo/bosun/issues/526)) ([e52b206](https://github.com/cameronsjo/bosun/commit/e52b2066a53c4855d1d80f2489d6bb52084cb178))
* **reconcile:** isolate SSH retries from app stderr ([#523](https://github.com/cameronsjo/bosun/issues/523)) ([c1c07af](https://github.com/cameronsjo/bosun/commit/c1c07af4c9133c7c917936ec046ed7d70127249c))

## [0.39.11](https://github.com/cameronsjo/bosun/compare/v0.39.10...v0.39.11) (2026-08-23)


### Bug Fixes

* **daemon:** distinguish ignored drift from resolution ([#518](https://github.com/cameronsjo/bosun/issues/518)) ([3b38815](https://github.com/cameronsjo/bosun/commit/3b38815789a360832f2c5980317b772d16cd5248))
* **daemon:** sanitize webhook pusher attribution ([#519](https://github.com/cameronsjo/bosun/issues/519)) ([28ec22d](https://github.com/cameronsjo/bosun/commit/28ec22dc8b5dca30c9736d775185408ace916246))
* **reconcile:** reject empty exec hook commands ([#520](https://github.com/cameronsjo/bosun/issues/520)) ([c56905e](https://github.com/cameronsjo/bosun/commit/c56905ebb355eacfba758a1e02a6534147eb3bcb))

## [0.39.10](https://github.com/cameronsjo/bosun/compare/v0.39.9...v0.39.10) (2026-08-23)


### Bug Fixes

* **daemon:** bound HTTP request headers ([#514](https://github.com/cameronsjo/bosun/issues/514)) ([67fe867](https://github.com/cameronsjo/bosun/commit/67fe86767a2d0dc56d0c9191f954353391ba6990))
* **reconcile:** reject invalid deploy snapshots ([#515](https://github.com/cameronsjo/bosun/issues/515)) ([cdcd4f2](https://github.com/cameronsjo/bosun/commit/cdcd4f2d6edcda62a8f40d697c38560e73397a30))
* **sops:** classify sanitized decryption errors ([#516](https://github.com/cameronsjo/bosun/issues/516)) ([0d11ba1](https://github.com/cameronsjo/bosun/commit/0d11ba100ad8ff7f3b67f08833d2819dba44143c))

## [0.39.9](https://github.com/cameronsjo/bosun/compare/v0.39.8...v0.39.9) (2026-08-23)


### Bug Fixes

* **cmd:** honor empty target override ([#510](https://github.com/cameronsjo/bosun/issues/510)) ([07843f7](https://github.com/cameronsjo/bosun/commit/07843f78420cbe212c256b4206b56982eb3581b6))
* **render:** confine template file reads ([#512](https://github.com/cameronsjo/bosun/issues/512)) ([1916ab3](https://github.com/cameronsjo/bosun/commit/1916ab30a713b474b9396e45be210fe9c8a7fcee))
* **sops:** infer secrets file format ([#511](https://github.com/cameronsjo/bosun/issues/511)) ([fdf4092](https://github.com/cameronsjo/bosun/commit/fdf40922357eb4865e778b71c69cdd6f868e614f))

## [0.39.8](https://github.com/cameronsjo/bosun/compare/v0.39.7...v0.39.8) (2026-08-23)


### Bug Fixes

* **daemon:** avoid false drift resolutions ([#509](https://github.com/cameronsjo/bosun/issues/509)) ([3552508](https://github.com/cameronsjo/bosun/commit/3552508ab98ea2adaa73406dd995018de5f40a71))
* **reconcile:** allow zero health gate timeout ([#507](https://github.com/cameronsjo/bosun/issues/507)) ([97e81c5](https://github.com/cameronsjo/bosun/commit/97e81c52bc53b9dfd05fe7c10ba393310a602dd0))
* **reconcile:** isolate hot-reload config slices ([#506](https://github.com/cameronsjo/bosun/issues/506)) ([d077ccc](https://github.com/cameronsjo/bosun/commit/d077ccc123b0a31ed4cb9b1b8df5c9723b998810))

## [0.39.7](https://github.com/cameronsjo/bosun/compare/v0.39.6...v0.39.7) (2026-08-23)


### Bug Fixes

* **drift:** resolve named target state files ([#503](https://github.com/cameronsjo/bosun/issues/503)) ([8af0ee4](https://github.com/cameronsjo/bosun/commit/8af0ee47d2397b8c5781a25e78d0f16c2e854aa2))
* **reconcile:** propagate deploy directory errors ([#504](https://github.com/cameronsjo/bosun/issues/504)) ([f78df14](https://github.com/cameronsjo/bosun/commit/f78df14fd19c0a42a673e0cd1ca846f426b555c0))
* **template:** fail on missing keys ([#502](https://github.com/cameronsjo/bosun/issues/502)) ([042cafb](https://github.com/cameronsjo/bosun/commit/042cafbc663adf2ee10b79af693e033af35afc9e))

## [0.39.6](https://github.com/cameronsjo/bosun/compare/v0.39.5...v0.39.6) (2026-08-22)


### Bug Fixes

* **reconcile:** detach remote cleanup from cancellation ([#500](https://github.com/cameronsjo/bosun/issues/500)) ([905f2bf](https://github.com/cameronsjo/bosun/commit/905f2bf2507cfa3fe296b0e66a8e2c59dff4d3bd))
* **reconcile:** skip symlinks during template copy ([#498](https://github.com/cameronsjo/bosun/issues/498)) ([965b5ca](https://github.com/cameronsjo/bosun/commit/965b5caa36f98bfc00957af7611a93da47453b8a))

## [0.39.5](https://github.com/cameronsjo/bosun/compare/v0.39.4...v0.39.5) (2026-08-22)


### Bug Fixes

* **ci:** require app token for release auto-merge ([#496](https://github.com/cameronsjo/bosun/issues/496)) ([02957c5](https://github.com/cameronsjo/bosun/commit/02957c5b408dd3bfa8252e9b3b1b8278d7f65800))
* **deps:** update Go dependencies ([05d7f49](https://github.com/cameronsjo/bosun/commit/05d7f490bb75a428aeddfc100ad296d72a4fda29))

## [0.39.4](https://github.com/cameronsjo/bosun/compare/v0.39.3...v0.39.4) (2026-08-22)


### Bug Fixes

* **cmd:** prepare reconcile state directory ([#492](https://github.com/cameronsjo/bosun/issues/492)) ([05ff6bf](https://github.com/cameronsjo/bosun/commit/05ff6bf919784e5db5b9ce4cb28ab664fb690aa6))
* **docker:** honor context cancellation while reading streams ([#487](https://github.com/cameronsjo/bosun/issues/487)) ([fd4c76d](https://github.com/cameronsjo/bosun/commit/fd4c76d001894089f14491bce1f58cf7c01f9160))
* **fileutil:** validate permissions before copy ([424c598](https://github.com/cameronsjo/bosun/commit/424c5989a48af5f0686cea4a026db332e36311ca))
* **reconcile:** handle file-directory transitions ([b7e405b](https://github.com/cameronsjo/bosun/commit/b7e405b028f3047bb09496361e8bd976bc0176b9))
* **reconcile:** honor configured health gate interval ([#489](https://github.com/cameronsjo/bosun/issues/489)) ([3ebc11b](https://github.com/cameronsjo/bosun/commit/3ebc11bac1c9b8f6e326922ba7671fec69ed57d2))
* **reconcile:** reap tar when ssh startup fails ([#488](https://github.com/cameronsjo/bosun/issues/488)) ([6b52585](https://github.com/cameronsjo/bosun/commit/6b52585a700d46579e2186423275f332411f0fef))
* **reconcile:** validate required SOPS metadata ([#490](https://github.com/cameronsjo/bosun/issues/490)) ([be472a5](https://github.com/cameronsjo/bosun/commit/be472a52a72a7b66df48f90157d669501917e095))

## [0.39.3](https://github.com/cameronsjo/bosun/compare/v0.39.2...v0.39.3) (2026-07-19)


### Bug Fixes

* template include allowlist, trigger body cap, fail-closed metrics auth ([#294](https://github.com/cameronsjo/bosun/issues/294), [#295](https://github.com/cameronsjo/bosun/issues/295), [#296](https://github.com/cameronsjo/bosun/issues/296)) ([1f3a4cf](https://github.com/cameronsjo/bosun/commit/1f3a4cf00dd9fd2ebc1bdb397cc18565e015aee0))

## [0.39.2](https://github.com/cameronsjo/bosun/compare/v0.39.1...v0.39.2) (2026-07-19)


### Bug Fixes

* content-free backup is not a rollback anchor; retention verifies backups ([#360](https://github.com/cameronsjo/bosun/issues/360), [#353](https://github.com/cameronsjo/bosun/issues/353)) ([1636248](https://github.com/cameronsjo/bosun/commit/1636248664595b8cd4aee9422e867c76b6260e91))

## [0.39.1](https://github.com/cameronsjo/bosun/compare/v0.39.0...v0.39.1) (2026-07-19)


### Bug Fixes

* full managed-tree rollback via RollbackSet chokepoint ([#445](https://github.com/cameronsjo/bosun/issues/445)) ([3473459](https://github.com/cameronsjo/bosun/commit/3473459bbb9462d3ba560e84c09722600f23c35f))

## [0.39.0](https://github.com/cameronsjo/bosun/compare/v0.38.5...v0.39.0) (2026-07-19)


### Features

* three-way health_gate_scope (critical|declared|off) with declared-service rollback ([#339](https://github.com/cameronsjo/bosun/issues/339)) ([fa0272f](https://github.com/cameronsjo/bosun/commit/fa0272fdfc4dba434c25e63ecd4c1a83cfec23d3))


### Bug Fixes

* record deploy success only after health verification, local-gated ([#336](https://github.com/cameronsjo/bosun/issues/336)) ([c54f051](https://github.com/cameronsjo/bosun/commit/c54f051d04623318b99778d6ff27543b9d01fd01))

## [0.38.5](https://github.com/cameronsjo/bosun/compare/v0.38.4...v0.38.5) (2026-07-19)


### Bug Fixes

* verify remote transfers before promotion, wire remote rollback, quote ssh argv ([#334](https://github.com/cameronsjo/bosun/issues/334), [#340](https://github.com/cameronsjo/bosun/issues/340), [#437](https://github.com/cameronsjo/bosun/issues/437)) ([8bdc263](https://github.com/cameronsjo/bosun/commit/8bdc2632d8b2a68bd06b0ffc2b1bc6b214811951))

## [0.38.4](https://github.com/cameronsjo/bosun/compare/v0.38.3...v0.38.4) (2026-07-18)


### Bug Fixes

* reconcile timeout guard, health-gate baseline, daemon panic recovery ([#444](https://github.com/cameronsjo/bosun/issues/444)) ([270fb2a](https://github.com/cameronsjo/bosun/commit/270fb2a84ee292527b78c04a3001f51fe28eca00))

## [0.38.3](https://github.com/cameronsjo/bosun/compare/v0.38.2...v0.38.3) (2026-07-18)


### Bug Fixes

* **reconcile:** write local backups with native Go tar; fail loudly on error ([#439](https://github.com/cameronsjo/bosun/issues/439)) ([70596d7](https://github.com/cameronsjo/bosun/commit/70596d75f0007968a250086a50fdc79db21a8028)), closes [#395](https://github.com/cameronsjo/bosun/issues/395) [#352](https://github.com/cameronsjo/bosun/issues/352)

## [0.38.2](https://github.com/cameronsjo/bosun/compare/v0.38.1...v0.38.2) (2026-07-18)


### Bug Fixes

* daemon resilience batch — readiness gate, self-heal force, breaker recovery ([#427](https://github.com/cameronsjo/bosun/issues/427)) ([e0d3a5c](https://github.com/cameronsjo/bosun/commit/e0d3a5cfeb9992c92e4744947a59bdba684be332))

## [0.38.1](https://github.com/cameronsjo/bosun/compare/v0.38.0...v0.38.1) (2026-07-18)


### Bug Fixes

* honor SSH host-key policy on deploy path ([#426](https://github.com/cameronsjo/bosun/issues/426)) ([38f5b6a](https://github.com/cameronsjo/bosun/commit/38f5b6a09c468de4682599ee2e126dc5e2fd7562))

## [0.38.0](https://github.com/cameronsjo/bosun/compare/v0.37.10...v0.38.0) (2026-07-17)


### ⚠ BREAKING CHANGES

* with no WEBHOOK_SECRET set, webhook trigger requests are rejected with 403. Set WEBHOOK_SECRET or opt out explicitly with BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true.

### Bug Fixes

* resilience slate — fail-closed webhooks ([#345](https://github.com/cameronsjo/bosun/issues/345)), default-target config ([#390](https://github.com/cameronsjo/bosun/issues/390)/[#391](https://github.com/cameronsjo/bosun/issues/391)), retain-old deploy swap ([#343](https://github.com/cameronsjo/bosun/issues/343)) ([2c75ca0](https://github.com/cameronsjo/bosun/commit/2c75ca023b8ff3c16a7d18d0b0012b6581452283))

## [0.37.10](https://github.com/cameronsjo/bosun/compare/v0.37.9...v0.37.10) (2026-07-02)


### Bug Fixes

* **reconcile:** BackupRemote fails on SSH error, verifies archive integrity, resets stream per retry ([#406](https://github.com/cameronsjo/bosun/issues/406)) ([e0eaa94](https://github.com/cameronsjo/bosun/commit/e0eaa9464d5de1c25f2d35ba4da5cf9a6e71f0d7))

## [0.37.9](https://github.com/cameronsjo/bosun/compare/v0.37.8...v0.37.9) (2026-07-02)


### Bug Fixes

* **drift:** validate drift_ignore types and globs at config load; correct type docs ([#409](https://github.com/cameronsjo/bosun/issues/409)) ([5ca4db0](https://github.com/cameronsjo/bosun/commit/5ca4db0b5d8d40d5724eea4b02f5f7491e6cc28c))

## [0.37.8](https://github.com/cameronsjo/bosun/compare/v0.37.7...v0.37.8) (2026-07-02)


### Bug Fixes

* **daemon:** bound startup/poll/self-heal reconciles with ReconcileTimeout ([#410](https://github.com/cameronsjo/bosun/issues/410)) ([706ef2d](https://github.com/cameronsjo/bosun/commit/706ef2d04cc550074fcca3e1b8a8c79a7383a10f))
* **drift:** don't advance alert throttle when delivery fails ([#408](https://github.com/cameronsjo/bosun/issues/408)) ([79a09e2](https://github.com/cameronsjo/bosun/commit/79a09e2e972109d45800230ce22dd13cd7852280))
* **reconcile:** auto-create lock file directory to prevent fresh-install paralysis ([#411](https://github.com/cameronsjo/bosun/issues/411)) ([ee5856a](https://github.com/cameronsjo/bosun/commit/ee5856a8919406c19ca8faff4a01ee52ef7690cd))

## [0.37.7](https://github.com/cameronsjo/bosun/compare/v0.37.6...v0.37.7) (2026-07-02)


### Bug Fixes

* **reconcile:** casefold reserved "default" target checks to prevent state fragmentation ([#407](https://github.com/cameronsjo/bosun/issues/407)) ([30aff14](https://github.com/cameronsjo/bosun/commit/30aff14b3f5250684ac13d7fce026b5ccb0153ef))

## [0.37.6](https://github.com/cameronsjo/bosun/compare/v0.37.5...v0.37.6) (2026-07-02)


### Bug Fixes

* **hooks:** fsync dest dir after rename; settle-delay default + doctor warn for FUSE/Unraid paths ([#402](https://github.com/cameronsjo/bosun/issues/402)) ([5d7902f](https://github.com/cameronsjo/bosun/commit/5d7902f331b8d4ef277a93231ab4900624086092))
* **hooks:** use doublestar so ** glob suffixes are honored ([#401](https://github.com/cameronsjo/bosun/issues/401)) ([e2670e6](https://github.com/cameronsjo/bosun/commit/e2670e61f6db92f3c943e6301fbdaa38144a799a))
* **reconcile:** health-gate rollback redeploys backup files instead of re-running the failed deploy ([#403](https://github.com/cameronsjo/bosun/issues/403)) ([c4c8146](https://github.com/cameronsjo/bosun/commit/c4c8146c5ed9647b2edc670c3d00191cd59218ab))
* **reconcile:** pollContainerHealth honors its timeout when the Docker API errors ([#404](https://github.com/cameronsjo/bosun/issues/404)) ([d69e759](https://github.com/cameronsjo/bosun/commit/d69e759bc80fda1af074c8ea62718fce09800a52))
* **reconcile:** record removeStaleFiles deletions so post-sync hooks fire on mixed commits ([#405](https://github.com/cameronsjo/bosun/issues/405)) ([8cade1c](https://github.com/cameronsjo/bosun/commit/8cade1ca2ba0ab0a142f6b1ecde34e3a079f483f))

## [0.37.5](https://github.com/cameronsjo/bosun/compare/v0.37.4...v0.37.5) (2026-05-28)


### Bug Fixes

* **reconcile:** scope pre-deploy backup to deployed config footprint ([#375](https://github.com/cameronsjo/bosun/issues/375)) ([ca1a30a](https://github.com/cameronsjo/bosun/commit/ca1a30ac20b42a736d5677107f6ddd53f40effe1))

## [0.37.4](https://github.com/cameronsjo/bosun/compare/v0.37.3...v0.37.4) (2026-05-28)


### Bug Fixes

* **reconcile:** harden deploy invariant with content-equality + symlink semantics ([#371](https://github.com/cameronsjo/bosun/issues/371)) ([c616c51](https://github.com/cameronsjo/bosun/commit/c616c511d6a9f6f4b67e414b48f7763ed78d55c2))

## [0.37.3](https://github.com/cameronsjo/bosun/compare/v0.37.2...v0.37.3) (2026-05-28)


### Bug Fixes

* **reconcile:** treat partial compose failure as deploy failure ([#333](https://github.com/cameronsjo/bosun/issues/333)) ([def175a](https://github.com/cameronsjo/bosun/commit/def175a660758779c224539b8dc8aebfd071ab23))

## [0.37.2](https://github.com/cameronsjo/bosun/compare/v0.37.1...v0.37.2) (2026-05-28)


### Bug Fixes

* **reconcile:** no-op content-hash sync no longer trips empty-write invariant ([#330](https://github.com/cameronsjo/bosun/issues/330)) ([a567eaf](https://github.com/cameronsjo/bosun/commit/a567eaf37aaf9b4224d58c9ed6a54260eaaae217))

## [0.37.1](https://github.com/cameronsjo/bosun/compare/v0.37.0...v0.37.1) (2026-05-26)


### Bug Fixes

* **reconcile:** managed-set prune ([#331](https://github.com/cameronsjo/bosun/issues/331)) + rollback archive extraction ([#332](https://github.com/cameronsjo/bosun/issues/332)/[#335](https://github.com/cameronsjo/bosun/issues/335)) ([#366](https://github.com/cameronsjo/bosun/issues/366)) ([c1ed700](https://github.com/cameronsjo/bosun/commit/c1ed70042009a4b87c351ae40b584db9e2f32788))

## [0.37.0](https://github.com/cameronsjo/bosun/compare/v0.36.0...v0.37.0) (2026-05-25)


### Features

* **log:** narrative structured logging across operational core ([#316](https://github.com/cameronsjo/bosun/issues/316)) ([6057d3d](https://github.com/cameronsjo/bosun/commit/6057d3de57aaa2808307035e4466353ea937e2c4))

## [0.36.0](https://github.com/cameronsjo/bosun/compare/v0.35.1...v0.36.0) (2026-05-25)


### Features

* **log:** structured logging for docker and manifest packages (bosun-ixv) ([#323](https://github.com/cameronsjo/bosun/issues/323)) ([e19a958](https://github.com/cameronsjo/bosun/commit/e19a9582d5e5d782362c26d03ce4daff7a6bb79d))

## [0.35.1](https://github.com/cameronsjo/bosun/compare/v0.35.0...v0.35.1) (2026-05-25)


### Bug Fixes

* **cmd:** bound recovery compose-up + cap webhook receiver body size (bosun-9nm) ([#321](https://github.com/cameronsjo/bosun/issues/321)) ([ded388e](https://github.com/cameronsjo/bosun/commit/ded388e91dee98630fa33cb9efc6617f2361e540))
* **reconcile:** stop pre-deploy backup wedging the reconcile (GH[#319](https://github.com/cameronsjo/bosun/issues/319)) ([#324](https://github.com/cameronsjo/bosun/issues/324)) ([e0748aa](https://github.com/cameronsjo/bosun/commit/e0748aa945ee5d0d36669553699ff3a64beb7022))

## [0.35.0](https://github.com/cameronsjo/bosun/compare/v0.34.3...v0.35.0) (2026-05-22)


### Features

* **reconcile:** suggest BOSUN_INFRA_DIR when compose dir is missing (GH[#214](https://github.com/cameronsjo/bosun/issues/214) Layer 3) ([#307](https://github.com/cameronsjo/bosun/issues/307)) ([4e49b6a](https://github.com/cameronsjo/bosun/commit/4e49b6ae014989927be9f972baa6eff284fb5b91))

## [0.34.3](https://github.com/cameronsjo/bosun/compare/v0.34.2...v0.34.3) (2026-05-20)


### Bug Fixes

* shell injection in remote SSH commands (Cluster A) ([#298](https://github.com/cameronsjo/bosun/issues/298)) ([f5a99cf](https://github.com/cameronsjo/bosun/commit/f5a99cf6453dae75cb1e0655157b137e520cf458))

## [0.34.2](https://github.com/cameronsjo/bosun/compare/v0.34.1...v0.34.2) (2026-05-20)


### Bug Fixes

* doctor and discovery diagnostic accuracy (Cluster J) ([#299](https://github.com/cameronsjo/bosun/issues/299)) ([a9ccc58](https://github.com/cameronsjo/bosun/commit/a9ccc582165ef8c712f367567aafa7aad75aaf8b))

## [0.34.1](https://github.com/cameronsjo/bosun/compare/v0.34.0...v0.34.1) (2026-05-20)


### Bug Fixes

* centralize BOSUN_X env-var precedence (Cluster G) ([#300](https://github.com/cameronsjo/bosun/issues/300)) ([9e6275a](https://github.com/cameronsjo/bosun/commit/9e6275a2e8b287edb8d0c27c2c24d91907beeaeb))

## [0.34.0](https://github.com/cameronsjo/bosun/compare/v0.33.3...v0.34.0) (2026-05-17)


### Features

* **docs:** revise pipeline and architecture diagrams ([0e0bbec](https://github.com/cameronsjo/bosun/commit/0e0bbec1cc86a4b1c11fc3e0b2bfe9f00af94eac))
* **reconcile:** deploy-sync invariants and per-file write observability ([#214](https://github.com/cameronsjo/bosun/issues/214)) ([fd41601](https://github.com/cameronsjo/bosun/commit/fd41601a77eda18f26fbcb1140132198ae32ae3b))

## [0.33.3](https://github.com/cameronsjo/bosun/compare/v0.33.2...v0.33.3) (2026-04-05)


### Bug Fixes

* deploy bug fixes — FUSE guard, HTTP force-trigger, name conflict warnings ([#222](https://github.com/cameronsjo/bosun/issues/222)) ([912260f](https://github.com/cameronsjo/bosun/commit/912260f7ff1c6bfe32525cf7b15cda525867a306))

## [0.33.2](https://github.com/cameronsjo/bosun/compare/v0.33.1...v0.33.2) (2026-04-05)


### Bug Fixes

* **reconcile:** local appdata path takes priority over secrets-based host ([2ffbba1](https://github.com/cameronsjo/bosun/commit/2ffbba16146d187bfc0934cff911ce5f4095477d))

## [0.33.1](https://github.com/cameronsjo/bosun/compare/v0.33.0...v0.33.1) (2026-03-26)


### Bug Fixes

* propagate span context and fix orphaned doc comment ([d653e25](https://github.com/cameronsjo/bosun/commit/d653e25950ebed33f6ea58941bc36f07226d3e4f))
* return matched count and error when Docker client unavailable ([b72df0b](https://github.com/cameronsjo/bosun/commit/b72df0bae2b792992672b8ea02fd5278bd67c838))

## [0.33.0](https://github.com/cameronsjo/bosun/compare/v0.32.6...v0.33.0) (2026-03-25)


### Features

* **reconcile:** hot-reload per-target operational overrides ([b1c749a](https://github.com/cameronsjo/bosun/commit/b1c749abadf798164b3928b28410c981b3c4ae2b))


### Bug Fixes

* address CodeRabbit review findings on ConfigField[T] PR ([931bc83](https://github.com/cameronsjo/bosun/commit/931bc8360d9e42e998c14af881ff988a11ad52ce))
* check os.Unsetenv error to satisfy errcheck lint ([1a76409](https://github.com/cameronsjo/bosun/commit/1a764095e681fd83fbe8b130748150fea151a9ab))
* **config:** return error when bosun.yaml exists but fails to parse ([200fd28](https://github.com/cameronsjo/bosun/commit/200fd2818a6274977085a5510ba97f35fe3e0453))
* ensure deterministic env state in HookSettleDelay test cases ([9dd5f6d](https://github.com/cameronsjo/bosun/commit/9dd5f6d42867997ae3357c154ef9e8dd297009be))
* **reconcile:** deploy mode secrets gap + per-target hot-reload ([fd19ed3](https://github.com/cameronsjo/bosun/commit/fd19ed324f35d9bd29b66bb1162c482f76319d8a))
* **reconcile:** propagate deploy mode to post-sync hooks and strengthen test assertions ([8a54cc5](https://github.com/cameronsjo/bosun/commit/8a54cc584ccaf942927bc719bf9dde9d68186c15))
* **reconcile:** resolve deploy mode using secrets-based target host ([1d2fcda](https://github.com/cameronsjo/bosun/commit/1d2fcdac3a10770b7b21158e355881d6dbed2b99))
* **reconcile:** surface clear error when appdata mount is inaccessible ([2777b96](https://github.com/cameronsjo/bosun/commit/2777b96fb57f92c765e0226f0966cdfbf3b3f2b5))
* **reconcile:** validate source directory exists in copyNonTemplateFiles ([ccffa64](https://github.com/cameronsjo/bosun/commit/ccffa64b93140956c8226d9a57677dd0c887ac54))

## [0.32.6](https://github.com/cameronsjo/bosun/compare/v0.32.5...v0.32.6) (2026-03-24)


### Bug Fixes

* **reconcile:** address CodeRabbit review feedback for removeStaleFiles ([94c3bb3](https://github.com/cameronsjo/bosun/commit/94c3bb32d4d671bdfb18e8b79aefa2ca382c2451))
* **reconcile:** log warnings when removeStaleFiles cannot delete files ([f39e4af](https://github.com/cameronsjo/bosun/commit/f39e4af836f84e3dc6d1dc7fac270321deccf117))

## [0.32.5](https://github.com/cameronsjo/bosun/compare/v0.32.4...v0.32.5) (2026-03-24)


### Bug Fixes

* **reconcile:** fire all post-sync hooks unconditionally for remote deploys ([1fe3b29](https://github.com/cameronsjo/bosun/commit/1fe3b29d6dd94015338aa753dc36cf51696094bf))
* **reconcile:** fire all post-sync hooks unconditionally for remote deploys ([54d22eb](https://github.com/cameronsjo/bosun/commit/54d22ebc61e76676be7f42ee1d7dde9bc6d2f4eb)), closes [#197](https://github.com/cameronsjo/bosun/issues/197)

## [0.32.4](https://github.com/cameronsjo/bosun/compare/v0.32.3...v0.32.4) (2026-03-23)


### Bug Fixes

* **reconcile:** render templates to correct staging path when InfraSubDir is set ([43f29b5](https://github.com/cameronsjo/bosun/commit/43f29b511cf824276c244a60271729b9c7987493))
* **reconcile:** render templates to correct staging path when InfraSubDir is set ([95b131e](https://github.com/cameronsjo/bosun/commit/95b131e411994efa1dc7ec9bee58f87c4277d9e0)), closes [#190](https://github.com/cameronsjo/bosun/issues/190)

## [0.32.3](https://github.com/cameronsjo/bosun/compare/v0.32.2...v0.32.3) (2026-03-23)


### Bug Fixes

* **deps:** patch critical grpc and high jsonparser vulnerabilities ([29a6064](https://github.com/cameronsjo/bosun/commit/29a606453e6aa53a299d2bcb6c32d43487748fd5))

## [0.32.2](https://github.com/cameronsjo/bosun/compare/v0.32.1...v0.32.2) (2026-03-23)


### Bug Fixes

* add bounds check to PrefixLatest ([ba66397](https://github.com/cameronsjo/bosun/commit/ba663970a2067f3bfe6926eea1c53d26bbefb82a))
* **reconcile:** prefix written file paths for post-sync hook matching ([6d6f047](https://github.com/cameronsjo/bosun/commit/6d6f0471dedeb5b44a4e8c623ebc3ec48c3c8240))
* **reconcile:** prefix written file paths for post-sync hook matching ([820045d](https://github.com/cameronsjo/bosun/commit/820045d94352aee7b7a39a947958d4618637c70c)), closes [#186](https://github.com/cameronsjo/bosun/issues/186)
* use filepath.Dir for file target prefix in PrefixLatest ([9ef0ea4](https://github.com/cameronsjo/bosun/commit/9ef0ea4f524e87b993e5b43388e2d160d7cf0473))
* use relative paths in DeployLocalFile WrittenFiles ([cbb398e](https://github.com/cameronsjo/bosun/commit/cbb398e75ed8727836814f70819d282d5a61fea1))

## [0.32.1](https://github.com/cameronsjo/bosun/compare/v0.32.0...v0.32.1) (2026-03-22)


### Bug Fixes

* address CodeRabbit findings on deploy-state PR ([92c67a2](https://github.com/cameronsjo/bosun/commit/92c67a2aafb3e2bb515a78729bbe1252c9540f54))
* address CodeRabbit R3 findings ([7bccfdd](https://github.com/cameronsjo/bosun/commit/7bccfddda146219abdc8361f121145626816b8f9))
* **reconcile:** remove ~/.ssh/known_hosts from SSH host key resolution ([9c2f513](https://github.com/cameronsjo/bosun/commit/9c2f513340e72dcab43977519c476b621026b956)), closes [#173](https://github.com/cameronsjo/bosun/issues/173)
* **reconcile:** use last deployed commit for deploy-path relevance diff ([3240691](https://github.com/cameronsjo/bosun/commit/3240691d82767025190f63ff5b6d0d7c11fd9a2b))
* **reconcile:** use last deployed commit for deploy-path relevance diff ([d1a7ad6](https://github.com/cameronsjo/bosun/commit/d1a7ad6fee447fd29b712aa27cca859aa3bc9467)), closes [#170](https://github.com/cameronsjo/bosun/issues/170)

## [0.32.0](https://github.com/cameronsjo/bosun/compare/v0.31.0...v0.32.0) (2026-03-21)


### Features

* **manifest:** add port registry with conflict detection ([ce97f07](https://github.com/cameronsjo/bosun/commit/ce97f073738966ed31cb94fe42e48fff5b9511d6))


### Bug Fixes

* **ports:** cap free-port range at 65535, handle float64 port entries ([58abb85](https://github.com/cameronsjo/bosun/commit/58abb859a7a611b51640c8d57335534d00d0831b))
* **ports:** normalize 0.0.0.0 and :: as wildcard bind addresses ([e82bbe6](https://github.com/cameronsjo/bosun/commit/e82bbe69f1542f11384290aad6b47d7ee105544d))

## [0.31.0](https://github.com/cameronsjo/bosun/compare/v0.30.4...v0.31.0) (2026-03-21)


### Features

* **daemon:** hot-reload bosun.yaml config on changes ([4db0bbc](https://github.com/cameronsjo/bosun/commit/4db0bbc40cd01e188ca8ec5711af4a8d9660c90f))


### Bug Fixes

* **daemon:** address CodeRabbit findings on force-flag PR ([1fcd7cd](https://github.com/cameronsjo/bosun/commit/1fcd7cdcc46907ef92b5593da8565d40571e67c8))
* **daemon:** address CodeRabbit findings on hot-reload PR ([ba7d151](https://github.com/cameronsjo/bosun/commit/ba7d1518f1d41d0b0cf0ba2cb0e996246f0f0b5e))
* **daemon:** propagate --force flag through socket trigger handler ([a3aa348](https://github.com/cameronsjo/bosun/commit/a3aa3488ec6ae62c57ef95e9a9135502d61e058a))
* **daemon:** use DefaultConfig for cooldown fallback, clarify reload design ([8267a72](https://github.com/cameronsjo/bosun/commit/8267a72becc80f904e8d8d0aefc8d5f078b1e911))

## [0.30.4](https://github.com/cameronsjo/bosun/compare/v0.30.3...v0.30.4) (2026-03-21)


### Bug Fixes

* **reconcile:** detect missing services in already-deployed commits ([9319717](https://github.com/cameronsjo/bosun/commit/93197178c9f11d9b5e59eeec2581c379234637d3))
* **reconcile:** skip symlinks during template file copy ([8a0bb18](https://github.com/cameronsjo/bosun/commit/8a0bb18f5479be2da6b4f091e164c7a704b7551b))

## [0.30.3](https://github.com/cameronsjo/bosun/compare/v0.30.2...v0.30.3) (2026-03-21)


### Bug Fixes

* **preflight:** address CodeRabbit review findings ([4f4077b](https://github.com/cameronsjo/bosun/commit/4f4077b80d6a5792e3183bd936ea2de2511406e6))
* **preflight:** validate SSH deploy key permissions ([1808a33](https://github.com/cameronsjo/bosun/commit/1808a33fe08e85b355534f64a99e0ee561551e4d))
* **preflight:** validate SSH deploy key permissions ([b04a8ac](https://github.com/cameronsjo/bosun/commit/b04a8ac799c60dfd242cf1795bfacca64d86c514)), closes [#172](https://github.com/cameronsjo/bosun/issues/172)

## [0.30.2](https://github.com/cameronsjo/bosun/compare/v0.30.1...v0.30.2) (2026-03-21)


### Bug Fixes

* **reconcile:** clone Command slice in clonePostSyncHooks ([3b086a8](https://github.com/cameronsjo/bosun/commit/3b086a87e1b5a2af154999585ab858ef3109f025))
* **reconcile:** deep-copy target slices and reject duplicate names ([6d27611](https://github.com/cameronsjo/bosun/commit/6d27611de5846b88e501ed118ecbb99a004af60a))
* **reconcile:** reject reserved 'default' target name, fix SecretsScope inheritance ([91c86e2](https://github.com/cameronsjo/bosun/commit/91c86e20b92bd0eb795a4eb18a0ec7eed4c9085b))

## [0.30.1](https://github.com/cameronsjo/bosun/compare/v0.30.0...v0.30.1) (2026-03-21)


### Bug Fixes

* **cmd:** address CodeRabbit findings on diagnostics split ([918d83d](https://github.com/cameronsjo/bosun/commit/918d83d015de3d0926bef7cbc262fe91079de6bf))
* **cmd:** address round 2 CodeRabbit nitpicks on diagnostics split ([cf37256](https://github.com/cameronsjo/bosun/commit/cf372565bb36033365cfbcc69f0d0a30ca315792))
* **cmd:** use tagged switch to satisfy staticcheck QF1003 ([1c94c7b](https://github.com/cameronsjo/bosun/commit/1c94c7b17c60370685cb404c08d524e6787a7bb3))

## [0.30.0](https://github.com/cameronsjo/bosun/compare/v0.29.2...v0.30.0) (2026-03-20)


### Features

* **alert:** add per-target context to alert titles ([823eba5](https://github.com/cameronsjo/bosun/commit/823eba56efd5a8a153a9400a2df8f6245644af09))
* **cmd:** add --target flag to reconcile and drift commands ([e04e914](https://github.com/cameronsjo/bosun/commit/e04e914c488f6f9b8e06389ccda90f81e6a2f0c3))
* multi-target reconciliation (one yacht, many ports) ([3fdb569](https://github.com/cameronsjo/bosun/commit/3fdb5695aabddd97dcf12f233fb8a95e91781490))
* **reconcile:** add Targets to ReloadedConfig for hot-reload ([93d9f7d](https://github.com/cameronsjo/bosun/commit/93d9f7dc714852802a9dcb59827ce862e526eb9e))


### Bug Fixes

* address CodeRabbit findings on test coverage PR ([9402acd](https://github.com/cameronsjo/bosun/commit/9402acddf7518dc12774da38e598dfc0429a31d8))
* address round 2 CodeRabbit findings ([00e0986](https://github.com/cameronsjo/bosun/commit/00e0986ea32d337a41fa430231a40a50102ce522))
* **reconcile:** address CodeRabbit review findings on multi-target ([c4e4b74](https://github.com/cameronsjo/bosun/commit/c4e4b749da192a8b5d5fcc071ee7e3c9dfbc429d))
* **reconcile:** address round 2 CodeRabbit findings ([f0393e3](https://github.com/cameronsjo/bosun/commit/f0393e36e6d4f02e69d6a02eb8eda5635adb2464))
* **reconcile:** move orphaned sendSuccessAlert docstring to correct function ([bd6780f](https://github.com/cameronsjo/bosun/commit/bd6780f438d86fc68c0965e6aebf24e6750ed9ea))
* **reconcile:** validate target names and document daemon limitations ([7d437d7](https://github.com/cameronsjo/bosun/commit/7d437d7159864c4f97a965a1ff352bf91463f7c6))

## [0.29.2](https://github.com/cameronsjo/bosun/compare/v0.29.1...v0.29.2) (2026-03-18)


### Bug Fixes

* **manifest:** address CodeRabbit review findings on dynamic targets ([f994e47](https://github.com/cameronsjo/bosun/commit/f994e47cc567dd489e5ec9296389c4f32d401499))

## [0.29.1](https://github.com/cameronsjo/bosun/compare/v0.29.0...v0.29.1) (2026-03-17)


### Bug Fixes

* **openspec:** address round 3 nitpicks ([309307f](https://github.com/cameronsjo/bosun/commit/309307fa2773f9a44aa87c94a7553bfd45a81a50))
* **openspec:** define unregistered target behavior ([8b60aaf](https://github.com/cameronsjo/bosun/commit/8b60aaf6bd0c85d3ef9cc754d52db780ddb3cd17))

## [0.29.0](https://github.com/cameronsjo/bosun/compare/v0.28.0...v0.29.0) (2026-03-16)


### Features

* **reconcile:** per-file compose up with isolated rollback ([864eddc](https://github.com/cameronsjo/bosun/commit/864eddcea41f27fe3e3fbbd1a9e111040b9f22a2))


### Bug Fixes

* **reconcile:** add timeout to Phase 2 orphan reconciliation pass ([2eb737c](https://github.com/cameronsjo/bosun/commit/2eb737cab91efd35f22be69a54be0cb53bf436d0))
* **reconcile:** disable --remove-orphans in Phase 1 and guard empty input ([183500e](https://github.com/cameronsjo/bosun/commit/183500eb5b6ad0d3bb573b536f2371b6686ffc5c))

## [0.28.0](https://github.com/cameronsjo/bosun/compare/v0.27.1...v0.28.0) (2026-03-16)


### Features

* add Claude Code plugin with onboarding skill ([db8bd2a](https://github.com/cameronsjo/bosun/commit/db8bd2a59a0d9ffc6a1eaf5ed4fa850a1717671c))
* add critical container health gate with rollback ([f3820fc](https://github.com/cameronsjo/bosun/commit/f3820fcd1753789a13084ed113ddb25b70116c65))
* add critical container health gate with rollback ([#129](https://github.com/cameronsjo/bosun/issues/129)) ([f3820fc](https://github.com/cameronsjo/bosun/commit/f3820fcd1753789a13084ed113ddb25b70116c65))
* add deploy resilience — alert throttling, --wait removal, post-sync hooks ([7b278d7](https://github.com/cameronsjo/bosun/commit/7b278d7c840fc4be6b4d95d5eaf92d1b20959bee))
* add native daemon mode with Unix socket API and webhook support ([34d05cf](https://github.com/cameronsjo/bosun/commit/34d05cf74f39ebc26d897c1265a3c4a17d27da4b))
* **alert:** add deploy success/failure notifications with services and duration ([819435b](https://github.com/cameronsjo/bosun/commit/819435b641ccb316f13fc94a19df6f93e5117081))
* **alert:** add deploy success/failure notifications with services and duration ([038b412](https://github.com/cameronsjo/bosun/commit/038b412d2600342d76dbfaa3b3fae27637a6036a))
* **alert:** add deploy success/failure notifications with services and duration ([#133](https://github.com/cameronsjo/bosun/issues/133)) ([819435b](https://github.com/cameronsjo/bosun/commit/819435b641ccb316f13fc94a19df6f93e5117081))
* **alert:** add drift alert debounce to suppress transient flaps ([#94](https://github.com/cameronsjo/bosun/issues/94)) ([8dc2d9b](https://github.com/cameronsjo/bosun/commit/8dc2d9b85850eb279d7381bcd339a80b5e42a0f4))
* **alert:** add generic webhook alert provider ([2cd2ca7](https://github.com/cameronsjo/bosun/commit/2cd2ca7e88ea889b8402d48ceda99cbb46cf9028))
* **alert:** add generic webhook alert provider ([1089be4](https://github.com/cameronsjo/bosun/commit/1089be4b7fcadbf0148db764022fb0093ad793ac))
* **alert:** add Slack webhook alert provider ([f2f2e73](https://github.com/cameronsjo/bosun/commit/f2f2e7303905e3c030bab41fb0d8a268b1df0e17))
* **alert:** add Slack webhook alert provider ([6143ca1](https://github.com/cameronsjo/bosun/commit/6143ca18ed72473490dc7ae1231d8563af266151))
* **api:** add Homepage dashboard widget endpoint ([ce60071](https://github.com/cameronsjo/bosun/commit/ce60071fbc641e686a81ddb04c573a0cfe562048)), closes [#36](https://github.com/cameronsjo/bosun/issues/36)
* apply essentials scaffold ([e877efb](https://github.com/cameronsjo/bosun/commit/e877efb809c9925f50b02f81a36d1ccd149e1127))
* **ci:** add Docker image build+push to release workflow ([a57475d](https://github.com/cameronsjo/bosun/commit/a57475d6f3d3141a3e6e6ab2a5cba0d33e17358e))
* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **cli:** add dynamic shell completions ([615f837](https://github.com/cameronsjo/bosun/commit/615f837da6710301e4c64d9092c917bba540a6a1))
* **cli:** add render command for local template preview ([b454313](https://github.com/cameronsjo/bosun/commit/b45431353561d943f36860918b5bd05b4badfcac))
* **config:** add configurable orphan container cleanup ([#93](https://github.com/cameronsjo/bosun/issues/93)) ([aa90339](https://github.com/cameronsjo/bosun/commit/aa903397397a08c75a004f19b564f14646e3b478))
* **config:** add critical containers and health gate timeout config surface ([339fcc0](https://github.com/cameronsjo/bosun/commit/339fcc02a838f76d1ed09e07cf5eaf849c3aae77))
* **config:** add post_sync_hooks to bosun.yaml config surface ([0396d60](https://github.com/cameronsjo/bosun/commit/0396d607abe2889c619a08b2932621c31611b9cd)), closes [#38](https://github.com/cameronsjo/bosun/issues/38)
* **daemon:** add BOSUN_INFRA_DIR env var support ([84f74a3](https://github.com/cameronsjo/bosun/commit/84f74a3dc23e9d207f1310b695ce5d1f666e92dd))
* **daemon:** add drift alert deduplication with per-item cooldown ([6efc0e6](https://github.com/cameronsjo/bosun/commit/6efc0e6b155adbcff4f38598aeb988bf3cf1ead7))
* **daemon:** add native daemon mode with HTTP server ([dea3ade](https://github.com/cameronsjo/bosun/commit/dea3ade4dd8395e78304aef6182a9286270d59db))
* **daemon:** add structured logging to API handlers and TCP auth ([8ca9409](https://github.com/cameronsjo/bosun/commit/8ca940926112c1628664b05d9f1f088633251c44))
* **daemon:** add subsystem breakdown to health endpoint ([f4e3aa5](https://github.com/cameronsjo/bosun/commit/f4e3aa597639e47f03a0d82d36bdf007523a8bbd))
* **daemon:** add subsystem breakdown to health endpoint ([25ca040](https://github.com/cameronsjo/bosun/commit/25ca040b14d11f20147ed2f8a8fe7c695b2b4a9f))
* **daemon:** add Unix socket API with multi-provider webhook support ([a43308e](https://github.com/cameronsjo/bosun/commit/a43308e6177d36a0767278d55e8557e92ed95ca6))
* **daemon:** replace hand-rolled metrics with Prometheus ([2cfcf14](https://github.com/cameronsjo/bosun/commit/2cfcf14efb048b826b7474f2009635c9f21f45f8))
* **daemon:** replace hand-rolled metrics with Prometheus ([03f1016](https://github.com/cameronsjo/bosun/commit/03f1016c7b2b537e7e282880c227374a79762683))
* **daemon:** Unix socket API with multi-provider webhooks ([6298f80](https://github.com/cameronsjo/bosun/commit/6298f80dfe3bbd2d31f1b221936cf9d6ece6dd3f))
* **docker:** add graceful container shutdown with configurable timeout ([4186310](https://github.com/cameronsjo/bosun/commit/41863106bfbc39b134212a1ba9de74cdc5ee81c0))
* **docker:** add graceful container shutdown with configurable timeout ([6eb33bd](https://github.com/cameronsjo/bosun/commit/6eb33bda9c48f1bc54abc37240ad1daccf2ae30a)), closes [#375](https://github.com/cameronsjo/bosun/issues/375)
* **docker:** add graceful container shutdown with configurable timeout ([#135](https://github.com/cameronsjo/bosun/issues/135)) ([4186310](https://github.com/cameronsjo/bosun/commit/41863106bfbc39b134212a1ba9de74cdc5ee81c0))
* **docs:** add mermaid-to-ascii rendering script ([cdd80ae](https://github.com/cameronsjo/bosun/commit/cdd80ae7a88df7a3b2b6d065faba41143119e14d))
* **docs:** render README diagrams as ASCII art ([4f2ea70](https://github.com/cameronsjo/bosun/commit/4f2ea70ae1e69472e5f4b14880b67192b484df53))
* **drift:** enrich unhealthy drift items with health check diagnostics ([58137ca](https://github.com/cameronsjo/bosun/commit/58137ca32c0180a52f8f2fed94b9b9419ab88ef1)), closes [#61](https://github.com/cameronsjo/bosun/issues/61)
* **git:** add SSH key file support for git operations ([fb26cde](https://github.com/cameronsjo/bosun/commit/fb26cde35b9e044f46d7061a2fb36e4a9140fe86))
* **hooks:** add exec action to post-sync hooks ([b966ae4](https://github.com/cameronsjo/bosun/commit/b966ae4f63909e440ff6cebeeba03e675ad87cab))
* **hooks:** add exec action to post-sync hooks ([4907039](https://github.com/cameronsjo/bosun/commit/49070392681b9c63d535c4f8a9bca0ed910dd027))
* **init:** add domain prompt and Traefik config generation ([b1fe645](https://github.com/cameronsjo/bosun/commit/b1fe6452bd5baeef19dc2a461ace10974ad11583))
* **log:** add ComponentCtx for context-aware logger construction ([cacb01e](https://github.com/cameronsjo/bosun/commit/cacb01e2fa9489f41f6fde23d9c1782a5d7492de))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **log:** adopt context-aware logger across codebase ([664f795](https://github.com/cameronsjo/bosun/commit/664f79538de70019415dfbd33b70c2d70ec61eb1))
* **log:** adopt context-aware logger across codebase ([#63](https://github.com/cameronsjo/bosun/issues/63)) ([664f795](https://github.com/cameronsjo/bosun/commit/664f79538de70019415dfbd33b70c2d70ec61eb1))
* **log:** enrich context at pipeline entry points and migrate sub-operations ([832fa8c](https://github.com/cameronsjo/bosun/commit/832fa8c1c4adee155d04a5fc5dcaebea77860aa7))
* **logging:** add debug logging to SOPS, template rendering, and snapshot operations ([b11d65b](https://github.com/cameronsjo/bosun/commit/b11d65b26cac59ae57108acbe48b3726c7968604))
* **logging:** add P3 logging to SSH auth, ConfigFromEnv, alert providers, and CLI commands ([a2106fb](https://github.com/cameronsjo/bosun/commit/a2106fbc8fb25c27957ee18ead0bd123cda934b4))
* **logging:** add structured logging across reconcile, daemon, and drift ([67b1a44](https://github.com/cameronsjo/bosun/commit/67b1a4445caae3ebf8cdf94caa1b673f32e9c851))
* **logging:** comprehensive structured logging and fixes from code review ([c46a5af](https://github.com/cameronsjo/bosun/commit/c46a5afefad9cf4d7b88e462b30db036784b5343))
* **log:** migrate docker client and add retry logging ([98d2200](https://github.com/cameronsjo/bosun/commit/98d220059489932743d2c949f324835fb3c7a732))
* **manifest:** add compose overrides and network merging ([9ca81d3](https://github.com/cameronsjo/bosun/commit/9ca81d3255f5ae9e9580906591542a067abcea8f))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **mascot:** add bosun mascot with transparent PNG pipeline ([7e489f6](https://github.com/cameronsjo/bosun/commit/7e489f66086415fadaadc1b940d273e10763cca2))
* **openspec:** formalize spec review workflow with Stage 1.5 gate ([9f1b827](https://github.com/cameronsjo/bosun/commit/9f1b827dd72714c8258a5d851e6542b467ce47ff))
* **openspec:** formalize spec review workflow with Stage 1.5 gate ([d7009a1](https://github.com/cameronsjo/bosun/commit/d7009a117da72ef18bf7a9b756f455521ecc35de))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **reconcile:** add alert throttling with exponential backoff ([f45498b](https://github.com/cameronsjo/bosun/commit/f45498be23bc02aa9baf55b8177971eb9782bcf5))
* **reconcile:** add content-hash file sync to skip unchanged writes ([6577383](https://github.com/cameronsjo/bosun/commit/6577383fa2e0dc91d1fe630496218f5d75da001d))
* **reconcile:** add deploy_paths allowlist for path-aware deploy skipping ([03191a8](https://github.com/cameronsjo/bosun/commit/03191a8319e6fc7617baf7196b75c804669fef76)), closes [#56](https://github.com/cameronsjo/bosun/issues/56)
* **reconcile:** add openspec proposal for declared-vs-actual state feedback loop ([3173f28](https://github.com/cameronsjo/bosun/commit/3173f283eff3e910bf80593eaec32a783b30732e))
* **reconcile:** add post-deploy health verification with polling ([16a434f](https://github.com/cameronsjo/bosun/commit/16a434f2d6f50918424c3a4cd4d111df1888c5d3))
* **reconcile:** add post-sync container restart hooks ([b71f494](https://github.com/cameronsjo/bosun/commit/b71f494f32e8847768fb60b855417adcaa0c4fe6))
* **reconcile:** add post-sync hook delay controls ([002fb99](https://github.com/cameronsjo/bosun/commit/002fb99a30b39f6cf1068c95b890798926a9335d))
* **reconcile:** add post-sync hook delay controls ([7c51f75](https://github.com/cameronsjo/bosun/commit/7c51f759b614e37599399e20d77b540a083e9aac))
* **reconcile:** add restart circuit breaker ([b959fc3](https://github.com/cameronsjo/bosun/commit/b959fc30cc2a748be34c8df3904aac4ddc0db7ae))
* **reconcile:** add restart circuit breaker to detect crash-looping containers ([36d3ac4](https://github.com/cameronsjo/bosun/commit/36d3ac4ae302a04f30bd5b669ac83258f7874efd))
* **reconcile:** add state-based deploy tracking and circuit breaker ([da1f923](https://github.com/cameronsjo/bosun/commit/da1f9236509b90baa03e526ce7eb9c4ae15e339c))
* **reconcile:** add state-based deploy tracking and circuit breaker ([bf34cf2](https://github.com/cameronsjo/bosun/commit/bf34cf2519cee5d67b304eb852b1d80ac8f6d77f))
* **reconcile:** add state-based deploy tracking with circuit breaker ([#27](https://github.com/cameronsjo/bosun/issues/27)) ([da1f923](https://github.com/cameronsjo/bosun/commit/da1f9236509b90baa03e526ce7eb9c4ae15e339c))
* **reconcile:** data-driven deploy paths ([5193fdd](https://github.com/cameronsjo/bosun/commit/5193fddda7ae3fdd7a1cd2823aedffba0cd73e06))
* **reconcile:** declared-vs-actual state feedback loop with drift detection ([d11b07d](https://github.com/cameronsjo/bosun/commit/d11b07d79ec3f4160858a218f5491539d39f2e41))
* **reconcile:** implement critical container health gate ([433d82c](https://github.com/cameronsjo/bosun/commit/433d82ceaa69f7a7b0eaaa0124af51da6f6003b6))
* **reconcile:** implement declared-vs-actual state feedback loop ([2346c87](https://github.com/cameronsjo/bosun/commit/2346c8767578cadd5212e10f293cc91900224806))
* **reconcile:** replace hardcoded deploy paths with auto-discovery ([6a17f59](https://github.com/cameronsjo/bosun/commit/6a17f5986c3ca861e78ccab81f2d46e292b3c658))
* **reconcile:** wire health gate into pipeline with rollback ([16d4927](https://github.com/cameronsjo/bosun/commit/16d4927cb4a1b34795de5a9d9b02feafafbec303))
* **retry:** add retry utility with exponential backoff and jitter ([cf45845](https://github.com/cameronsjo/bosun/commit/cf45845722cfd9b019a7eac47893cd45fb228d12))
* **retry:** add retry utility with exponential backoff and jitter ([f5c033a](https://github.com/cameronsjo/bosun/commit/f5c033a35ae6490add73d0f9fa14d2b2f11583df))
* **sentry:** add opt-in error tracking and performance monitoring ([dd4d6f5](https://github.com/cameronsjo/bosun/commit/dd4d6f5901eaf15a2e62ff94a7ba7dc8aa386482))
* **sentry:** add opt-in error tracking and performance monitoring ([a04087f](https://github.com/cameronsjo/bosun/commit/a04087f4358d917157f01ee854e73c6463b271ca))
* **traefik:** add batteries-included security defaults (Phase 1) ([999d25d](https://github.com/cameronsjo/bosun/commit/999d25d45cf5e5803b415c05451061ffb878c669))
* **traefik:** add upgrade command and doctor diagnostics (Phase 2) ([e9b1e01](https://github.com/cameronsjo/bosun/commit/e9b1e0140aecc44e8cfb755505f87a804ba60cc7))
* **traefik:** batteries-included security defaults ([bec448c](https://github.com/cameronsjo/bosun/commit/bec448c26f02c06e363b2341ccf908d8b727b10f))
* **tunnel:** add structured logging to cloudflare and tailscale providers ([bcc1724](https://github.com/cameronsjo/bosun/commit/bcc1724a937efd5051453d9cd1b7a824da102a9c))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* add missing language tag to fenced code block in commands.md ([eaafd88](https://github.com/cameronsjo/bosun/commit/eaafd8838ee39b3a061c07ef08502282e4c2b84e))
* add text language specifier to remaining code blocks in gitops comparison (MD040) ([d5ac933](https://github.com/cameronsjo/bosun/commit/d5ac9335b81bd2ea135149728d12c1058c69b9f5))
* address CodeRabbit follow-up comments from PR [#42](https://github.com/cameronsjo/bosun/issues/42) round 2 ([0694912](https://github.com/cameronsjo/bosun/commit/0694912a386de9b7036cb8db4e18b63f81b44cc5))
* address CodeRabbit PR [#42](https://github.com/cameronsjo/bosun/issues/42) review — 16 items across docs, specs, and scripts ([9e8e6ef](https://github.com/cameronsjo/bosun/commit/9e8e6ef6250bad854f241f71b23c5b3843470b37))
* address CodeRabbit review and CI lint failures ([774f98b](https://github.com/cameronsjo/bosun/commit/774f98bc4032225d35ae43db6dea21cd0d5618fc))
* address CodeRabbit review feedback ([03ae721](https://github.com/cameronsjo/bosun/commit/03ae721edebb2e87886d1347998f622436b931b8))
* address CodeRabbit review round 8 findings ([f1984fe](https://github.com/cameronsjo/bosun/commit/f1984fedb9177cbf76eca9aa306203bc831dd5b4))
* address CodeRabbit round 2 review feedback ([307c4b9](https://github.com/cameronsjo/bosun/commit/307c4b972fde77cd3b2292ab9bedc8d2dc8150a2))
* address CodeRabbit round 3 review feedback ([e7a57db](https://github.com/cameronsjo/bosun/commit/e7a57db548531a758204eaed4b66f4220332efa4))
* **alert:** address CodeRabbit findings on Slack provider ([8b1f5c3](https://github.com/cameronsjo/bosun/commit/8b1f5c3efc3cf2d1f5dc69d300b16053eeacb386))
* **alert:** address CodeRabbit findings on webhook provider ([fa75633](https://github.com/cameronsjo/bosun/commit/fa756331fe5c9c87a56fef71389f79bd197ec48b))
* **alert:** tighten test assertions for metadata absence and duration bounds ([5bc9415](https://github.com/cameronsjo/bosun/commit/5bc94153682b7d91546c6719477127df5a038bee))
* **alert:** wire httptest server in severity skip test and move assertions out of handler goroutine ([fd38c96](https://github.com/cameronsjo/bosun/commit/fd38c9602259ba5e9a0336835ea0b1e7becf8ad2))
* **ci:** bump golangci-lint image from v1.64 to v2.1 ([b68e7fe](https://github.com/cameronsjo/bosun/commit/b68e7fef8295c54f689cc5adb38991afe40c8bc3))
* **ci:** bump minor version on feat commits pre-1.0 ([0f4bcdd](https://github.com/cameronsjo/bosun/commit/0f4bcdd85ca9c6e9ae4cd9b198ebf53305eca5c3))
* **ci:** checkout release tag instead of HEAD for goreleaser ([d29549a](https://github.com/cameronsjo/bosun/commit/d29549af5b1d23bd11eeab94a29eb8eaeec507a7))
* **ci:** disable cosign signing in goreleaser ([fcdd747](https://github.com/cameronsjo/bosun/commit/fcdd7473af61ba8b2205324fdacad1cc8bcffed9))
* **ci:** disable docker builds in goreleaser ([a24a9bb](https://github.com/cameronsjo/bosun/commit/a24a9bbe5073f4f600cdec1bd3cbe4496d059eba))
* **ci:** disable SLSA attestation step ([e8c922c](https://github.com/cameronsjo/bosun/commit/e8c922cc157e09ef3a26a876085125f2e9d16fbd))
* **ci:** graceful fallback when release App token is not configured ([197f460](https://github.com/cameronsjo/bosun/commit/197f46019818f015dfb683a8c3775a5c7a75ae71))
* **ci:** increase max-turns and add timeout for code review ([5323f49](https://github.com/cameronsjo/bosun/commit/5323f49a303ad23a9156e15dc4797d9a0c670e73))
* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** migrate golangci-lint to v2 and fix all errcheck/staticcheck violations ([379408d](https://github.com/cameronsjo/bosun/commit/379408d19ae71b3e31da9bd99c91317aea71ff16))
* **ci:** move fromJSON out of env block to prevent template error ([5831547](https://github.com/cameronsjo/bosun/commit/58315474a81b92a681f58fd9442fbae8d7372523))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** remove goreleaser prefix from exec commands ([02f0e00](https://github.com/cameronsjo/bosun/commit/02f0e00c581dfbbdf0354b553c88c7e5a084a5f2))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** upgrade Claude workflow permissions to write for PRs and issues ([0b7a6ec](https://github.com/cameronsjo/bosun/commit/0b7a6ecb89f6392a22f79787be71263836d0b9c3))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use GitHub App token for release PR auto-merge ([3cee031](https://github.com/cameronsjo/bosun/commit/3cee031bfdb4d9a4aba07011d66b1b26dc51f1a5))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **config:** change InfraSubDir default from 'infrastructure' to '.' ([7759a86](https://github.com/cameronsjo/bosun/commit/7759a86139413a8343f6b9da2ffddfb2bc48c278))
* **daemon,tunnel:** neutralize audit log message and redact cloudflared stderr ([83c242f](https://github.com/cameronsjo/bosun/commit/83c242f9a51d6b83f77e316c5725161766603a73))
* **daemon:** add panic recovery to background goroutines ([306ad06](https://github.com/cameronsjo/bosun/commit/306ad064d336d6453f09c71ea7af433d5b63d32e))
* **daemon:** inject mock Docker client in health subsystem tests for CI ([d775cab](https://github.com/cameronsjo/bosun/commit/d775cabdde0c0f8b05e962e646679c83df665e0c))
* **daemon:** load post_sync_hooks from bosun.yaml in ConfigFromEnv ([2e1a952](https://github.com/cameronsjo/bosun/commit/2e1a952df6f499d61e6df93d1beba7ae4ae2ec6b)), closes [#49](https://github.com/cameronsjo/bosun/issues/49)
* **daemon:** panic recovery and template path validation ([cc4d378](https://github.com/cameronsjo/bosun/commit/cc4d37800195622c1fb1f387c856833963992694))
* **daemon:** use live Docker ping for health subsystem check ([71ca556](https://github.com/cameronsjo/bosun/commit/71ca5568b61194ddea71fc13e85a7e7804a60b2c))
* **daemon:** validate non-positive duration env vars for timeouts ([f288e76](https://github.com/cameronsjo/bosun/commit/f288e76a058536a4191f3d64324f336ff6932070))
* **deps:** bump go.opentelemetry.io/otel/sdk to v1.40.0 ([#103](https://github.com/cameronsjo/bosun/issues/103)) ([d5bb4a0](https://github.com/cameronsjo/bosun/commit/d5bb4a05fef822c6ff33e368099a44bc7d5bd83d))
* **deps:** run go mod tidy for prometheus dependency ([d441093](https://github.com/cameronsjo/bosun/commit/d441093172477c29f3c06082eff8f3ed77fd6baf))
* **deps:** upgrade go-git and edwards25519 to patch security vulnerabilities ([6b785c5](https://github.com/cameronsjo/bosun/commit/6b785c5dff8e6a87dd4826efac1caa45df7b8e1f))
* **deps:** upgrade otel SDK to v1.42.0 to resolve CVE path hijacking ([720a6cb](https://github.com/cameronsjo/bosun/commit/720a6cb57bb8515f27cf5422e58b458342f464be))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))
* **docker:** create /var/run/bosun directory in container image ([4f7a8fb](https://github.com/cameronsjo/bosun/commit/4f7a8fb3ba800ebb45977e17c907a746e103250f))
* **docker:** simplify Dockerfile to use bosun daemon directly ([5f291ed](https://github.com/cameronsjo/bosun/commit/5f291ed97d0776d87f9c6040713f8ec283a9b322))
* **drift:** address review findings from PR [#29](https://github.com/cameronsjo/bosun/issues/29) ([a409723](https://github.com/cameronsjo/bosun/commit/a409723434d993761eee64e4f44b833a73975015))
* **drift:** include container names in drift check log entries ([c94a671](https://github.com/cameronsjo/bosun/commit/c94a6712a57d6d5f32aa610afb04d775a20c831b)), closes [#61](https://github.com/cameronsjo/bosun/issues/61)
* **hooks:** address CodeRabbit findings on exec post-sync hooks ([7d48c57](https://github.com/cameronsjo/bosun/commit/7d48c572c092fa20a0ce77df49cac1cc560412a9))
* **lint:** add nolint directives for deprecated Docker SDK types ([ff1dc4e](https://github.com/cameronsjo/bosun/commit/ff1dc4e740b6a3a07609f91540f6e606183dfb39))
* **lint:** fix all remaining errcheck issues in webhook.go ([bf8f3f7](https://github.com/cameronsjo/bosun/commit/bf8f3f7c4ea3ec8cd9e35a452eeaea2814b7e66d))
* **lint:** fix remaining cmd.Help errcheck issues ([3a0b94d](https://github.com/cameronsjo/bosun/commit/3a0b94dae9ab304954ba092b701fb81af315f91a))
* **lint:** remove unused completeProvisionNames function ([e5e27e6](https://github.com/cameronsjo/bosun/commit/e5e27e6f6daa7d1ee51e199687c71a295e1e7f86))
* **lint:** resolve all remaining errcheck issues ([4c618df](https://github.com/cameronsjo/bosun/commit/4c618dfc98877de1035f8ff61bd6f7902cee6119))
* **lint:** resolve errcheck and unused function lint errors ([7fc9e37](https://github.com/cameronsjo/bosun/commit/7fc9e373912dabeb613479c0a94859c1efeeaf0d))
* **lint:** resolve errcheck in drift command and daemon startup ([a1bbe25](https://github.com/cameronsjo/bosun/commit/a1bbe25068d86263c5915c5d77421013657298fb))
* **lint:** resolve errcheck issues in daemon package ([28b0f7b](https://github.com/cameronsjo/bosun/commit/28b0f7b6bd3295e4fd79fe6fb7ba0189260dbfab))
* **lint:** resolve errcheck violations and add local lint targets ([7c61406](https://github.com/cameronsjo/bosun/commit/7c614064aa4288a9876be81a482460378f92903d))
* **lint:** resolve remaining errcheck issues ([87507d4](https://github.com/cameronsjo/bosun/commit/87507d45555ad2ef1f0ea6f56507a0b8aa97d9a3))
* **lock:** implement proper Windows file locking with LockFileEx ([a21df66](https://github.com/cameronsjo/bosun/commit/a21df6684bf0ba407deafeef2608c878ecb19b92))
* **log:** address CodeRabbit review feedback ([18af41b](https://github.com/cameronsjo/bosun/commit/18af41b89ae1634cb6a18879d148a10d1789c385))
* **log:** address CodeRabbit round 2 review feedback ([0f378a8](https://github.com/cameronsjo/bosun/commit/0f378a80ab6dfa02910b6c859bf85f09bf5af538))
* **log:** complete ComponentCtx migration for remaining call sites ([6e8d510](https://github.com/cameronsjo/bosun/commit/6e8d51076e1a7bdfdf72f818ef5b092f99c03d49))
* **logging:** add structured logging to remote deploy ops and replace ui.* in daemon paths ([27d492f](https://github.com/cameronsjo/bosun/commit/27d492f09bb275f0dc7f14ae62c171e6e3f811f6))
* **logging:** address CodeRabbit review feedback across 13 files ([cc03511](https://github.com/cameronsjo/bosun/commit/cc035118a8bfcf737c79cc8f2f0a25efe8832896))
* **logging:** address CodeRabbit review round 2 ([c8bef3d](https://github.com/cameronsjo/bosun/commit/c8bef3dc8bf8ba4b3dadd123ccdc7bf0eb71461e))
* **logging:** replace ui.* with structured logging in daemon audit middleware and add retry logging ([fc3565f](https://github.com/cameronsjo/bosun/commit/fc3565f7451f03c5f340b9d8525acdbd40f17b08))
* **log:** use FromContext to avoid zerolog key duplication ([170915e](https://github.com/cameronsjo/bosun/commit/170915e45a7e1fcece598355c5d4a9e0d3c572db))
* **observability:** add structured logging to drift detection pipeline ([f0bbdca](https://github.com/cameronsjo/bosun/commit/f0bbdcaf14fb0dce67d3c3ef0adfc4fa01b010d5))
* **openspec:** add failure scenarios and clarify pull interaction for image policy ([e4386a3](https://github.com/cameronsjo/bosun/commit/e4386a355ffb6bc4ecc6551b0088c358ab4c39db))
* **openspec:** address CodeRabbit findings on deploy paths proposal ([ba9d64e](https://github.com/cameronsjo/bosun/commit/ba9d64e26aef3fd404d528147e6cd83309b5076e))
* **openspec:** address CodeRabbit findings on image update policy proposal ([2f2a748](https://github.com/cameronsjo/bosun/commit/2f2a748d3cfb56aca4aab2858a2596d3fb3fb013))
* **openspec:** address CodeRabbit findings on manifest schema proposal ([4864c9e](https://github.com/cameronsjo/bosun/commit/4864c9eea586f983b51c5635fe103867e3547735))
* **openspec:** polish manifest schema spec wording ([ecd60f3](https://github.com/cameronsjo/bosun/commit/ecd60f3103f174fa1e34991d14108f539499bafd))
* **openspec:** use SHALL in Drift Alerts requirement description ([6f969d7](https://github.com/cameronsjo/bosun/commit/6f969d7b0860f8b2d127bfd312ac242a7cc7417e))
* **reconcile:** address CodeRabbit findings on atomic deploy ([c8c8e05](https://github.com/cameronsjo/bosun/commit/c8c8e05d570c403c2a8e7f3267b1f5384aac6f64))
* **reconcile:** address CodeRabbit review feedback ([1469ed9](https://github.com/cameronsjo/bosun/commit/1469ed9a0cbef90ed78e609b3d27eecac0efd194))
* **reconcile:** address CodeRabbit review findings for restart breaker ([9321408](https://github.com/cameronsjo/bosun/commit/93214081eb2d8b736751f1ea8b99f70cfafce9c1))
* **reconcile:** address CodeRabbit review findings on health gate ([9c173be](https://github.com/cameronsjo/bosun/commit/9c173beb39e452b6fc7ecd52b8a6ee70abf30d27))
* **reconcile:** alert on all pipeline failure stages with on_failure/on_success gates ([#95](https://github.com/cameronsjo/bosun/issues/95)) ([3974504](https://github.com/cameronsjo/bosun/commit/39745046a602aa2a6fc9c2b1cc70c32d4bf01483))
* **reconcile:** classify compose failures to tolerate unhealthy containers ([#92](https://github.com/cameronsjo/bosun/issues/92)) ([d73332e](https://github.com/cameronsjo/bosun/commit/d73332edceae9141ae257f5fcd2e4018f0062c34))
* **reconcile:** deploy all compose files, not just core.yml ([98d470e](https://github.com/cameronsjo/bosun/commit/98d470e1846f00b00b6d5a6c55860ae88b5e0d98))
* **reconcile:** fail fast when pre-deploy NeedsRedeploy persistence fails ([c838c1f](https://github.com/cameronsjo/bosun/commit/c838c1f685677ec9b7eef3354a9144236d1681fb))
* **reconcile:** fire post-sync hooks when DiffFiles fails on shallow repo ([a5757eb](https://github.com/cameronsjo/bosun/commit/a5757ebe86e6fbc3f8ad6c4e86fe7822eddc0074)), closes [#55](https://github.com/cameronsjo/bosun/issues/55)
* **reconcile:** gate Compose Manager sync on discovered compose target ([64aa37a](https://github.com/cameronsjo/bosun/commit/64aa37a0811885af3f0aefc19274230b662e8df9))
* **reconcile:** make compose up timeout configurable via BOSUN_COMPOSE_UP_TIMEOUT ([b3e0b8a](https://github.com/cameronsjo/bosun/commit/b3e0b8a7906efe4e7b00aa7b875c1be3ef5d652f)), closes [#83](https://github.com/cameronsjo/bosun/issues/83)
* **reconcile:** override go-git DefaultAuthBuilder for SSH without agent ([4b0b831](https://github.com/cameronsjo/bosun/commit/4b0b83192ed92d74c672fe2bbdd116e263748ff7))
* **reconcile:** post-sync hooks regression + deploy_paths allowlist ([fa922da](https://github.com/cameronsjo/bosun/commit/fa922dabb4e7186b12b92bd05bbd442d87ced364))
* **reconcile:** propagate remote compose up failure ([b56697a](https://github.com/cameronsjo/bosun/commit/b56697a3a6880e1f7cf467ded4174de3b98e0a6d))
* **reconcile:** propagate remote compose up failure instead of swallowing ([540e99f](https://github.com/cameronsjo/bosun/commit/540e99ff4c63149e6bc3014ba577967fe893a9a5))
* **reconcile:** reload bosun.yaml from repo after git pull ([2e55bc2](https://github.com/cameronsjo/bosun/commit/2e55bc268f78dabf59ea3c559148c3a78a55ef42))
* **reconcile:** remove --wait from compose up, add unhealthy container alerts ([91bd3bb](https://github.com/cameronsjo/bosun/commit/91bd3bb8798d8e976e436f9fd0f8482c1ac41c70))
* **reconcile:** skip permission test when running as root ([7aac83b](https://github.com/cameronsjo/bosun/commit/7aac83b2fc5dd488caeab00a72e2fc4230acf971))
* **reconcile:** track partial deploy failure for retry on next reconcile ([dda6ea8](https://github.com/cameronsjo/bosun/commit/dda6ea8907004b71c408c83b000077a47e3ab314))
* **reconcile:** track partial deploy failure for retry on next reconcile ([cc3aa0f](https://github.com/cameronsjo/bosun/commit/cc3aa0fe01fec80056d91f1d9a2d65402d6f44ee))
* **reconcile:** track partial deploy failure for retry on next reconcile ([#132](https://github.com/cameronsjo/bosun/issues/132)) ([dda6ea8](https://github.com/cameronsjo/bosun/commit/dda6ea8907004b71c408c83b000077a47e3ab314))
* **reconcile:** use atomic rename-aside pattern in DeployLocal ([ebc918c](https://github.com/cameronsjo/bosun/commit/ebc918cfdbb42cb4ea1751649bdec6dde5b56c29))
* **reconcile:** use atomic rename-aside pattern in DeployLocal ([e2dcf44](https://github.com/cameronsjo/bosun/commit/e2dcf444f33fbabd2836215c7acd845b5da6ea26))
* **reconcile:** use known_hosts for SSH host key verification ([f41eecd](https://github.com/cameronsjo/bosun/commit/f41eecd718bcc56d186c2826e8c229bc32b7a97f))
* **reconcile:** use nil guards for deploy sync reload and add env vars to docs ([43d5148](https://github.com/cameronsjo/bosun/commit/43d5148a5ea3fac40000c9310d87b90632f4ab2d))
* **reconcile:** validate paths in template include and fromJsonFile ([50da42f](https://github.com/cameronsjo/bosun/commit/50da42f9f151f8296f727bfdc984e1eab0471115))
* **reconcile:** warn on dirty repo instead of blocking pull ([c82e91c](https://github.com/cameronsjo/bosun/commit/c82e91cc6217ab4fcbe96afe20622d3025b9505d))
* **release:** fix goreleaser config and lint issues ([477102c](https://github.com/cameronsjo/bosun/commit/477102ccb5f810c4d6cd6efeb9ff4be0b751b251))
* resolve 11 bugs and code quality issues across codebase ([4c714a4](https://github.com/cameronsjo/bosun/commit/4c714a476bcc3f5b34bf9cc3ff6e39c2206a4ecd))
* resolve 3 low-hanging issues from codebase investigation ([e3cfedd](https://github.com/cameronsjo/bosun/commit/e3cfedd7e74cec0351b754cbe7dcff2e57db6960))
* resolve 3 low-hanging issues from codebase investigation ([06c2d31](https://github.com/cameronsjo/bosun/commit/06c2d31dc8023581320dfbc2be7c3ec04dde325c))
* resolve 6 just-do-it issues from backlog ([022c408](https://github.com/cameronsjo/bosun/commit/022c4083cbebf849c32d334f17e01de898e998c0))
* resolve merge conflicts with main ([5ba4823](https://github.com/cameronsjo/bosun/commit/5ba4823e32cdd9de655a5bbe592d5610b3ee2d84))
* **retry:** address CodeRabbit findings on retry utility ([b5fef4f](https://github.com/cameronsjo/bosun/commit/b5fef4f43594c37242a68b9e55d78e580e8af0eb))
* **scripts:** harden diagram renderer per CodeRabbit review ([afe34f2](https://github.com/cameronsjo/bosun/commit/afe34f2470f4150061937ecfc7e64395baf99d1b))
* **sentry:** remove redundant io.Writer type assertion ([fca288a](https://github.com/cameronsjo/bosun/commit/fca288a839e21274cc46222af215392bab175d02))
* **spec:** address CodeRabbit findings on auth health gate ([ea83fbd](https://github.com/cameronsjo/bosun/commit/ea83fbdb883d6559b32c7130012121ef90736b96))
* **spec:** clarify rollback is local-only per CodeRabbit review ([0cd0321](https://github.com/cameronsjo/bosun/commit/0cd0321667189eb068c12cea42b99d7906334b04))


### Performance Improvements

* **ci:** parallelize test, lint, and webui in Dagger pipeline ([26aaaa5](https://github.com/cameronsjo/bosun/commit/26aaaa5ae21e0b4636359c49b3beaa48312d61fd))


### Reverts

* undo golangci-lint v2 bump (needs separate migration) ([0650a1a](https://github.com/cameronsjo/bosun/commit/0650a1a38a242fe122f079fd0ea129740ae457f6))
* undo otel SDK bump that broke CI Go version ([40ae291](https://github.com/cameronsjo/bosun/commit/40ae29187b3a39f8bdcf63776c7c8951c6c59bb8))

## [0.27.1](https://github.com/cameronsjo/bosun/compare/v0.27.0...v0.27.1) (2026-03-14)


### Bug Fixes

* **openspec:** polish manifest schema spec wording ([ecd60f3](https://github.com/cameronsjo/bosun/commit/ecd60f3103f174fa1e34991d14108f539499bafd))

## [0.27.0](https://github.com/cameronsjo/bosun/compare/v0.26.0...v0.27.0) (2026-03-14)


### Features

* **docker:** add graceful container shutdown with configurable timeout ([4186310](https://github.com/cameronsjo/bosun/commit/41863106bfbc39b134212a1ba9de74cdc5ee81c0))
* **docker:** add graceful container shutdown with configurable timeout ([6eb33bd](https://github.com/cameronsjo/bosun/commit/6eb33bda9c48f1bc54abc37240ad1daccf2ae30a)), closes [#375](https://github.com/cameronsjo/bosun/issues/375)
* **docker:** add graceful container shutdown with configurable timeout ([#135](https://github.com/cameronsjo/bosun/issues/135)) ([4186310](https://github.com/cameronsjo/bosun/commit/41863106bfbc39b134212a1ba9de74cdc5ee81c0))


### Bug Fixes

* **openspec:** address CodeRabbit findings on deploy paths proposal ([ba9d64e](https://github.com/cameronsjo/bosun/commit/ba9d64e26aef3fd404d528147e6cd83309b5076e))
* **reconcile:** fail fast when pre-deploy NeedsRedeploy persistence fails ([c838c1f](https://github.com/cameronsjo/bosun/commit/c838c1f685677ec9b7eef3354a9144236d1681fb))
* **reconcile:** track partial deploy failure for retry on next reconcile ([dda6ea8](https://github.com/cameronsjo/bosun/commit/dda6ea8907004b71c408c83b000077a47e3ab314))
* **reconcile:** track partial deploy failure for retry on next reconcile ([cc3aa0f](https://github.com/cameronsjo/bosun/commit/cc3aa0fe01fec80056d91f1d9a2d65402d6f44ee))
* **reconcile:** track partial deploy failure for retry on next reconcile ([#132](https://github.com/cameronsjo/bosun/issues/132)) ([dda6ea8](https://github.com/cameronsjo/bosun/commit/dda6ea8907004b71c408c83b000077a47e3ab314))

## [0.26.0](https://github.com/cameronsjo/bosun/compare/v0.25.1...v0.26.0) (2026-03-13)


### Features

* add critical container health gate with rollback ([f3820fc](https://github.com/cameronsjo/bosun/commit/f3820fcd1753789a13084ed113ddb25b70116c65))
* add critical container health gate with rollback ([#129](https://github.com/cameronsjo/bosun/issues/129)) ([f3820fc](https://github.com/cameronsjo/bosun/commit/f3820fcd1753789a13084ed113ddb25b70116c65))


### Bug Fixes

* **reconcile:** address CodeRabbit review findings on health gate ([9c173be](https://github.com/cameronsjo/bosun/commit/9c173beb39e452b6fc7ecd52b8a6ee70abf30d27))

## [0.25.1](https://github.com/cameronsjo/bosun/compare/v0.25.0...v0.25.1) (2026-03-13)


### Bug Fixes

* **reconcile:** propagate remote compose up failure ([b56697a](https://github.com/cameronsjo/bosun/commit/b56697a3a6880e1f7cf467ded4174de3b98e0a6d))
* **reconcile:** propagate remote compose up failure instead of swallowing ([540e99f](https://github.com/cameronsjo/bosun/commit/540e99ff4c63149e6bc3014ba577967fe893a9a5))

## [0.25.0](https://github.com/cameronsjo/bosun/compare/v0.24.0...v0.25.0) (2026-03-13)


### Features

* **hooks:** add exec action to post-sync hooks ([b966ae4](https://github.com/cameronsjo/bosun/commit/b966ae4f63909e440ff6cebeeba03e675ad87cab))

## [0.24.0](https://github.com/cameronsjo/bosun/compare/v0.23.0...v0.24.0) (2026-03-13)


### Features

* add bosun CLI and restore ASCII diagram to README ([1081e8d](https://github.com/cameronsjo/bosun/commit/1081e8d21f6846da3a1e3c79b6fb66d588ccadcf))
* add Claude Code plugin with onboarding skill ([db8bd2a](https://github.com/cameronsjo/bosun/commit/db8bd2a59a0d9ffc6a1eaf5ed4fa850a1717671c))
* add deploy resilience — alert throttling, --wait removal, post-sync hooks ([7b278d7](https://github.com/cameronsjo/bosun/commit/7b278d7c840fc4be6b4d95d5eaf92d1b20959bee))
* add native daemon mode with Unix socket API and webhook support ([34d05cf](https://github.com/cameronsjo/bosun/commit/34d05cf74f39ebc26d897c1265a3c4a17d27da4b))
* **alert:** add drift alert debounce to suppress transient flaps ([#94](https://github.com/cameronsjo/bosun/issues/94)) ([8dc2d9b](https://github.com/cameronsjo/bosun/commit/8dc2d9b85850eb279d7381bcd339a80b5e42a0f4))
* **alert:** add generic webhook alert provider ([2cd2ca7](https://github.com/cameronsjo/bosun/commit/2cd2ca7e88ea889b8402d48ceda99cbb46cf9028))
* **alert:** add generic webhook alert provider ([1089be4](https://github.com/cameronsjo/bosun/commit/1089be4b7fcadbf0148db764022fb0093ad793ac))
* **alert:** add native alerting system with Discord, SendGrid, Twilio ([7126cf4](https://github.com/cameronsjo/bosun/commit/7126cf48303c446f4aef07dc5289cca9fc816cd7))
* **alert:** add Slack webhook alert provider ([f2f2e73](https://github.com/cameronsjo/bosun/commit/f2f2e7303905e3c030bab41fb0d8a268b1df0e17))
* **alert:** add Slack webhook alert provider ([6143ca1](https://github.com/cameronsjo/bosun/commit/6143ca18ed72473490dc7ae1231d8563af266151))
* **api:** add Homepage dashboard widget endpoint ([ce60071](https://github.com/cameronsjo/bosun/commit/ce60071fbc641e686a81ddb04c573a0cfe562048)), closes [#36](https://github.com/cameronsjo/bosun/issues/36)
* apply essentials scaffold ([e877efb](https://github.com/cameronsjo/bosun/commit/e877efb809c9925f50b02f81a36d1ccd149e1127))
* **ci:** add Docker image build+push to release workflow ([a57475d](https://github.com/cameronsjo/bosun/commit/a57475d6f3d3141a3e6e6ab2a5cba0d33e17358e))
* **ci:** add GitHub Actions CI/CD and self-update command ([fad639d](https://github.com/cameronsjo/bosun/commit/fad639d3b8ae24a0180de303802e942e817e7bea))
* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **ci:** replace manual release with release-please ([d270336](https://github.com/cameronsjo/bosun/commit/d270336e631b05eee4d7cacb0285bee72527da8e))
* **cli:** add bosun drift command for config drift detection ([f615103](https://github.com/cameronsjo/bosun/commit/f61510340678d0ffb3d69e78c83766e597d9249a))
* **cli:** add bosun log command for release history ([1287ab6](https://github.com/cameronsjo/bosun/commit/1287ab68ba256fbcd99c61b52be8cc876ae1b579))
* **cli:** add core commands and P2 features ([e43080a](https://github.com/cameronsjo/bosun/commit/e43080a3eca55f30ad0c692a483103726c134d9d))
* **cli:** add dynamic shell completions ([615f837](https://github.com/cameronsjo/bosun/commit/615f837da6710301e4c64d9092c917bba540a6a1))
* **cli:** add render command for local template preview ([b454313](https://github.com/cameronsjo/bosun/commit/b45431353561d943f36860918b5bd05b4badfcac))
* **cli:** add secret pirate aliases 🏴‍☠️ ([7edd376](https://github.com/cameronsjo/bosun/commit/7edd3760a8461af1690dad4076e996acf9ec52a0))
* **composer:** implement service composer for Phase 1 ([537c2f4](https://github.com/cameronsjo/bosun/commit/537c2f401ea48ddf5c8673b558b57a4c0a84fa43))
* **config:** add configurable orphan container cleanup ([#93](https://github.com/cameronsjo/bosun/issues/93)) ([aa90339](https://github.com/cameronsjo/bosun/commit/aa903397397a08c75a004f19b564f14646e3b478))
* **config:** add post_sync_hooks to bosun.yaml config surface ([0396d60](https://github.com/cameronsjo/bosun/commit/0396d607abe2889c619a08b2932621c31611b9cd)), closes [#38](https://github.com/cameronsjo/bosun/issues/38)
* **daemon:** add BOSUN_INFRA_DIR env var support ([84f74a3](https://github.com/cameronsjo/bosun/commit/84f74a3dc23e9d207f1310b695ce5d1f666e92dd))
* **daemon:** add drift alert deduplication with per-item cooldown ([6efc0e6](https://github.com/cameronsjo/bosun/commit/6efc0e6b155adbcff4f38598aeb988bf3cf1ead7))
* **daemon:** add native daemon mode with HTTP server ([dea3ade](https://github.com/cameronsjo/bosun/commit/dea3ade4dd8395e78304aef6182a9286270d59db))
* **daemon:** add structured logging to API handlers and TCP auth ([8ca9409](https://github.com/cameronsjo/bosun/commit/8ca940926112c1628664b05d9f1f088633251c44))
* **daemon:** add subsystem breakdown to health endpoint ([f4e3aa5](https://github.com/cameronsjo/bosun/commit/f4e3aa597639e47f03a0d82d36bdf007523a8bbd))
* **daemon:** add subsystem breakdown to health endpoint ([25ca040](https://github.com/cameronsjo/bosun/commit/25ca040b14d11f20147ed2f8a8fe7c695b2b4a9f))
* **daemon:** add Unix socket API with multi-provider webhook support ([a43308e](https://github.com/cameronsjo/bosun/commit/a43308e6177d36a0767278d55e8557e92ed95ca6))
* **daemon:** replace hand-rolled metrics with Prometheus ([2cfcf14](https://github.com/cameronsjo/bosun/commit/2cfcf14efb048b826b7474f2009635c9f21f45f8))
* **daemon:** replace hand-rolled metrics with Prometheus ([03f1016](https://github.com/cameronsjo/bosun/commit/03f1016c7b2b537e7e282880c227374a79762683))
* **daemon:** Unix socket API with multi-provider webhooks ([6298f80](https://github.com/cameronsjo/bosun/commit/6298f80dfe3bbd2d31f1b221936cf9d6ece6dd3f))
* **docs:** add mermaid-to-ascii rendering script ([cdd80ae](https://github.com/cameronsjo/bosun/commit/cdd80ae7a88df7a3b2b6d065faba41143119e14d))
* **docs:** render README diagrams as ASCII art ([4f2ea70](https://github.com/cameronsjo/bosun/commit/4f2ea70ae1e69472e5f4b14880b67192b484df53))
* **drift:** enrich unhealthy drift items with health check diagnostics ([58137ca](https://github.com/cameronsjo/bosun/commit/58137ca32c0180a52f8f2fed94b9b9419ab88ef1)), closes [#61](https://github.com/cameronsjo/bosun/issues/61)
* **git:** add SSH key file support for git operations ([fb26cde](https://github.com/cameronsjo/bosun/commit/fb26cde35b9e044f46d7061a2fb36e4a9140fe86))
* **go:** add comprehensive tests and release config (Phases 8-9) ([c48eb42](https://github.com/cameronsjo/bosun/commit/c48eb42ae495335a746902d564cf2a393a89103d))
* **go:** implement phases 2-5 in parallel ([78d62cd](https://github.com/cameronsjo/bosun/commit/78d62cd3ca7dc7d20bfcca4b1ff07c6cccd62bf4))
* **go:** implement phases 6-7 (init, comms, reconcile) ([6761e8c](https://github.com/cameronsjo/bosun/commit/6761e8caa9fb155b02c3fd26496a202d706e12b1))
* **go:** scaffold Go CLI foundation (Phase 1) ([6d7fcf9](https://github.com/cameronsjo/bosun/commit/6d7fcf9614229661c897037428062942094e4c8b))
* **init:** add domain prompt and Traefik config generation ([b1fe645](https://github.com/cameronsjo/bosun/commit/b1fe6452bd5baeef19dc2a461ace10974ad11583))
* initial unops scaffold ([2f1b379](https://github.com/cameronsjo/bosun/commit/2f1b3798e148a27c52e59b98a23b81cc6d12b76b))
* **lint:** add port conflict detection ([957cf9a](https://github.com/cameronsjo/bosun/commit/957cf9af19aec6b1b9d83ed50b45b13d031b3175))
* **log:** add ComponentCtx for context-aware logger construction ([cacb01e](https://github.com/cameronsjo/bosun/commit/cacb01e2fa9489f41f6fde23d9c1782a5d7492de))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **log:** adopt context-aware logger across codebase ([664f795](https://github.com/cameronsjo/bosun/commit/664f79538de70019415dfbd33b70c2d70ec61eb1))
* **log:** adopt context-aware logger across codebase ([#63](https://github.com/cameronsjo/bosun/issues/63)) ([664f795](https://github.com/cameronsjo/bosun/commit/664f79538de70019415dfbd33b70c2d70ec61eb1))
* **log:** enrich context at pipeline entry points and migrate sub-operations ([832fa8c](https://github.com/cameronsjo/bosun/commit/832fa8c1c4adee155d04a5fc5dcaebea77860aa7))
* **logging:** add debug logging to SOPS, template rendering, and snapshot operations ([b11d65b](https://github.com/cameronsjo/bosun/commit/b11d65b26cac59ae57108acbe48b3726c7968604))
* **logging:** add P3 logging to SSH auth, ConfigFromEnv, alert providers, and CLI commands ([a2106fb](https://github.com/cameronsjo/bosun/commit/a2106fbc8fb25c27957ee18ead0bd123cda934b4))
* **logging:** add structured logging across reconcile, daemon, and drift ([67b1a44](https://github.com/cameronsjo/bosun/commit/67b1a4445caae3ebf8cdf94caa1b673f32e9c851))
* **logging:** comprehensive structured logging and fixes from code review ([c46a5af](https://github.com/cameronsjo/bosun/commit/c46a5afefad9cf4d7b88e462b30db036784b5343))
* **log:** migrate docker client and add retry logging ([98d2200](https://github.com/cameronsjo/bosun/commit/98d220059489932743d2c949f324835fb3c7a732))
* **manifest:** add 'needs' shorthand for dependencies ([5df611e](https://github.com/cameronsjo/bosun/commit/5df611e9d541858efe15d4888f7cdda521d79859))
* **manifest:** add compose overrides and network merging ([9ca81d3](https://github.com/cameronsjo/bosun/commit/9ca81d3255f5ae9e9580906591542a067abcea8f))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **mascot:** add bosun mascot with transparent PNG pipeline ([7e489f6](https://github.com/cameronsjo/bosun/commit/7e489f66086415fadaadc1b940d273e10763cca2))
* **mayday:** add rollback snapshots ([5b54cc2](https://github.com/cameronsjo/bosun/commit/5b54cc250e38e6afc18dc6876b0352da3314f023))
* **openspec:** formalize spec review workflow with Stage 1.5 gate ([9f1b827](https://github.com/cameronsjo/bosun/commit/9f1b827dd72714c8258a5d851e6542b467ce47ff))
* **openspec:** formalize spec review workflow with Stage 1.5 gate ([d7009a1](https://github.com/cameronsjo/bosun/commit/d7009a117da72ef18bf7a9b756f455521ecc35de))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **provision:** add values overlays for env-specific config ([e07c238](https://github.com/cameronsjo/bosun/commit/e07c238f2a20d29bcec52bc6926a463ba34e11c8))
* rebrand to bosun with Below Deck nautical theme ([3672125](https://github.com/cameronsjo/bosun/commit/3672125f66c997be1aafaa103243dacac503abd1))
* **reconcile:** add alert throttling with exponential backoff ([f45498b](https://github.com/cameronsjo/bosun/commit/f45498be23bc02aa9baf55b8177971eb9782bcf5))
* **reconcile:** add content-hash file sync to skip unchanged writes ([6577383](https://github.com/cameronsjo/bosun/commit/6577383fa2e0dc91d1fe630496218f5d75da001d))
* **reconcile:** add deploy_paths allowlist for path-aware deploy skipping ([03191a8](https://github.com/cameronsjo/bosun/commit/03191a8319e6fc7617baf7196b75c804669fef76)), closes [#56](https://github.com/cameronsjo/bosun/issues/56)
* **reconcile:** add openspec proposal for declared-vs-actual state feedback loop ([3173f28](https://github.com/cameronsjo/bosun/commit/3173f283eff3e910bf80593eaec32a783b30732e))
* **reconcile:** add post-deploy health verification with polling ([16a434f](https://github.com/cameronsjo/bosun/commit/16a434f2d6f50918424c3a4cd4d111df1888c5d3))
* **reconcile:** add post-sync container restart hooks ([b71f494](https://github.com/cameronsjo/bosun/commit/b71f494f32e8847768fb60b855417adcaa0c4fe6))
* **reconcile:** add post-sync hook delay controls ([002fb99](https://github.com/cameronsjo/bosun/commit/002fb99a30b39f6cf1068c95b890798926a9335d))
* **reconcile:** add post-sync hook delay controls ([7c51f75](https://github.com/cameronsjo/bosun/commit/7c51f759b614e37599399e20d77b540a083e9aac))
* **reconcile:** add restart circuit breaker ([b959fc3](https://github.com/cameronsjo/bosun/commit/b959fc30cc2a748be34c8df3904aac4ddc0db7ae))
* **reconcile:** add restart circuit breaker to detect crash-looping containers ([36d3ac4](https://github.com/cameronsjo/bosun/commit/36d3ac4ae302a04f30bd5b669ac83258f7874efd))
* **reconcile:** add state-based deploy tracking and circuit breaker ([da1f923](https://github.com/cameronsjo/bosun/commit/da1f9236509b90baa03e526ce7eb9c4ae15e339c))
* **reconcile:** add state-based deploy tracking and circuit breaker ([bf34cf2](https://github.com/cameronsjo/bosun/commit/bf34cf2519cee5d67b304eb852b1d80ac8f6d77f))
* **reconcile:** add state-based deploy tracking with circuit breaker ([#27](https://github.com/cameronsjo/bosun/issues/27)) ([da1f923](https://github.com/cameronsjo/bosun/commit/da1f9236509b90baa03e526ce7eb9c4ae15e339c))
* **reconcile:** declared-vs-actual state feedback loop with drift detection ([d11b07d](https://github.com/cameronsjo/bosun/commit/d11b07d79ec3f4160858a218f5491539d39f2e41))
* **reconcile:** implement declared-vs-actual state feedback loop ([2346c87](https://github.com/cameronsjo/bosun/commit/2346c8767578cadd5212e10f293cc91900224806))
* **release:** add cosign signing, SLSA attestation, and install script ([62c5da6](https://github.com/cameronsjo/bosun/commit/62c5da61f0ae97826fb3da2fd56dc33014a6442f))
* **release:** add Docker image build to goreleaser ([2dd0297](https://github.com/cameronsjo/bosun/commit/2dd02974c86fda14e699d70484d64c196b520b12))
* remove external CLI dependencies, add schema versioning ([a248732](https://github.com/cameronsjo/bosun/commit/a2487329cf264594936e09e1a6fe96491f0fcc8d))
* **retry:** add retry utility with exponential backoff and jitter ([cf45845](https://github.com/cameronsjo/bosun/commit/cf45845722cfd9b019a7eac47893cd45fb228d12))
* **retry:** add retry utility with exponential backoff and jitter ([f5c033a](https://github.com/cameronsjo/bosun/commit/f5c033a35ae6490add73d0f9fa14d2b2f11583df))
* **sentry:** add opt-in error tracking and performance monitoring ([dd4d6f5](https://github.com/cameronsjo/bosun/commit/dd4d6f5901eaf15a2e62ff94a7ba7dc8aa386482))
* **sentry:** add opt-in error tracking and performance monitoring ([a04087f](https://github.com/cameronsjo/bosun/commit/a04087f4358d917157f01ee854e73c6463b271ca))
* **traefik:** add batteries-included security defaults (Phase 1) ([999d25d](https://github.com/cameronsjo/bosun/commit/999d25d45cf5e5803b415c05451061ffb878c669))
* **traefik:** add upgrade command and doctor diagnostics (Phase 2) ([e9b1e01](https://github.com/cameronsjo/bosun/commit/e9b1e0140aecc44e8cfb755505f87a804ba60cc7))
* **traefik:** batteries-included security defaults ([bec448c](https://github.com/cameronsjo/bosun/commit/bec448c26f02c06e363b2341ccf908d8b727b10f))
* **tunnel:** add structured logging to cloudflare and tailscale providers ([bcc1724](https://github.com/cameronsjo/bosun/commit/bcc1724a937efd5051453d9cd1b7a824da102a9c))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* add missing language tag to fenced code block in commands.md ([eaafd88](https://github.com/cameronsjo/bosun/commit/eaafd8838ee39b3a061c07ef08502282e4c2b84e))
* add text language specifier to remaining code blocks in gitops comparison (MD040) ([d5ac933](https://github.com/cameronsjo/bosun/commit/d5ac9335b81bd2ea135149728d12c1058c69b9f5))
* address CodeRabbit follow-up comments from PR [#42](https://github.com/cameronsjo/bosun/issues/42) round 2 ([0694912](https://github.com/cameronsjo/bosun/commit/0694912a386de9b7036cb8db4e18b63f81b44cc5))
* address CodeRabbit PR [#42](https://github.com/cameronsjo/bosun/issues/42) review — 16 items across docs, specs, and scripts ([9e8e6ef](https://github.com/cameronsjo/bosun/commit/9e8e6ef6250bad854f241f71b23c5b3843470b37))
* address CodeRabbit review and CI lint failures ([774f98b](https://github.com/cameronsjo/bosun/commit/774f98bc4032225d35ae43db6dea21cd0d5618fc))
* address CodeRabbit review feedback ([03ae721](https://github.com/cameronsjo/bosun/commit/03ae721edebb2e87886d1347998f622436b931b8))
* address CodeRabbit review round 8 findings ([f1984fe](https://github.com/cameronsjo/bosun/commit/f1984fedb9177cbf76eca9aa306203bc831dd5b4))
* address CodeRabbit round 2 review feedback ([307c4b9](https://github.com/cameronsjo/bosun/commit/307c4b972fde77cd3b2292ab9bedc8d2dc8150a2))
* address CodeRabbit round 3 review feedback ([e7a57db](https://github.com/cameronsjo/bosun/commit/e7a57db548531a758204eaed4b66f4220332efa4))
* address critical and high severity production issues ([b84a025](https://github.com/cameronsjo/bosun/commit/b84a025a9ab3386d562578248a597b33e41dbc17))
* address critical edge cases from security analysis ([5926c4f](https://github.com/cameronsjo/bosun/commit/5926c4f876aba2cb1ba4f808e305f5fb4cc01785))
* address low-priority edge cases and improve UX ([a99a8a9](https://github.com/cameronsjo/bosun/commit/a99a8a977759d0abd2fb839191f4f7d33bf14543))
* address medium-priority edge cases and add preflight checks ([63d4fe8](https://github.com/cameronsjo/bosun/commit/63d4fe8f401ccf455235b0a4f24cdc6be739b9b2))
* address remaining high-priority edge cases ([a05f483](https://github.com/cameronsjo/bosun/commit/a05f483cd2337dedca1e242d3c7a4f484fbcd313))
* **alert:** address CodeRabbit findings on Slack provider ([8b1f5c3](https://github.com/cameronsjo/bosun/commit/8b1f5c3efc3cf2d1f5dc69d300b16053eeacb386))
* **alert:** address CodeRabbit findings on webhook provider ([fa75633](https://github.com/cameronsjo/bosun/commit/fa756331fe5c9c87a56fef71389f79bd197ec48b))
* **alert:** wire httptest server in severity skip test and move assertions out of handler goroutine ([fd38c96](https://github.com/cameronsjo/bosun/commit/fd38c9602259ba5e9a0336835ea0b1e7becf8ad2))
* **ci:** bootstrap release-please and increase lint timeout ([46ff5fc](https://github.com/cameronsjo/bosun/commit/46ff5fc1b620f8079b8455e8a88365c707438e49))
* **ci:** bump minor version on feat commits pre-1.0 ([0f4bcdd](https://github.com/cameronsjo/bosun/commit/0f4bcdd85ca9c6e9ae4cd9b198ebf53305eca5c3))
* **ci:** checkout release tag instead of HEAD for goreleaser ([d29549a](https://github.com/cameronsjo/bosun/commit/d29549af5b1d23bd11eeab94a29eb8eaeec507a7))
* **ci:** disable cosign signing in goreleaser ([fcdd747](https://github.com/cameronsjo/bosun/commit/fcdd7473af61ba8b2205324fdacad1cc8bcffed9))
* **ci:** disable docker builds in goreleaser ([a24a9bb](https://github.com/cameronsjo/bosun/commit/a24a9bbe5073f4f600cdec1bd3cbe4496d059eba))
* **ci:** disable SLSA attestation step ([e8c922c](https://github.com/cameronsjo/bosun/commit/e8c922cc157e09ef3a26a876085125f2e9d16fbd))
* **ci:** graceful fallback when release App token is not configured ([197f460](https://github.com/cameronsjo/bosun/commit/197f46019818f015dfb683a8c3775a5c7a75ae71))
* **ci:** increase max-turns and add timeout for code review ([5323f49](https://github.com/cameronsjo/bosun/commit/5323f49a303ad23a9156e15dc4797d9a0c670e73))
* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** move fromJSON out of env block to prevent template error ([5831547](https://github.com/cameronsjo/bosun/commit/58315474a81b92a681f58fd9442fbae8d7372523))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** remove goreleaser prefix from exec commands ([02f0e00](https://github.com/cameronsjo/bosun/commit/02f0e00c581dfbbdf0354b553c88c7e5a084a5f2))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** upgrade Claude workflow permissions to write for PRs and issues ([0b7a6ec](https://github.com/cameronsjo/bosun/commit/0b7a6ecb89f6392a22f79787be71263836d0b9c3))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use GitHub App token for release PR auto-merge ([3cee031](https://github.com/cameronsjo/bosun/commit/3cee031bfdb4d9a4aba07011d66b1b26dc51f1a5))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **config:** change InfraSubDir default from 'infrastructure' to '.' ([7759a86](https://github.com/cameronsjo/bosun/commit/7759a86139413a8343f6b9da2ffddfb2bc48c278))
* **daemon,tunnel:** neutralize audit log message and redact cloudflared stderr ([83c242f](https://github.com/cameronsjo/bosun/commit/83c242f9a51d6b83f77e316c5725161766603a73))
* **daemon:** add panic recovery to background goroutines ([306ad06](https://github.com/cameronsjo/bosun/commit/306ad064d336d6453f09c71ea7af433d5b63d32e))
* **daemon:** inject mock Docker client in health subsystem tests for CI ([d775cab](https://github.com/cameronsjo/bosun/commit/d775cabdde0c0f8b05e962e646679c83df665e0c))
* **daemon:** load post_sync_hooks from bosun.yaml in ConfigFromEnv ([2e1a952](https://github.com/cameronsjo/bosun/commit/2e1a952df6f499d61e6df93d1beba7ae4ae2ec6b)), closes [#49](https://github.com/cameronsjo/bosun/issues/49)
* **daemon:** panic recovery and template path validation ([cc4d378](https://github.com/cameronsjo/bosun/commit/cc4d37800195622c1fb1f387c856833963992694))
* **daemon:** use live Docker ping for health subsystem check ([71ca556](https://github.com/cameronsjo/bosun/commit/71ca5568b61194ddea71fc13e85a7e7804a60b2c))
* **daemon:** validate non-positive duration env vars for timeouts ([f288e76](https://github.com/cameronsjo/bosun/commit/f288e76a058536a4191f3d64324f336ff6932070))
* **deps:** bump go.opentelemetry.io/otel/sdk to v1.40.0 ([#103](https://github.com/cameronsjo/bosun/issues/103)) ([d5bb4a0](https://github.com/cameronsjo/bosun/commit/d5bb4a05fef822c6ff33e368099a44bc7d5bd83d))
* **deps:** run go mod tidy for prometheus dependency ([d441093](https://github.com/cameronsjo/bosun/commit/d441093172477c29f3c06082eff8f3ed77fd6baf))
* **deps:** upgrade go-git and edwards25519 to patch security vulnerabilities ([6b785c5](https://github.com/cameronsjo/bosun/commit/6b785c5dff8e6a87dd4826efac1caa45df7b8e1f))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))
* **docker:** create /var/run/bosun directory in container image ([4f7a8fb](https://github.com/cameronsjo/bosun/commit/4f7a8fb3ba800ebb45977e17c907a746e103250f))
* **docker:** simplify Dockerfile to use bosun daemon directly ([5f291ed](https://github.com/cameronsjo/bosun/commit/5f291ed97d0776d87f9c6040713f8ec283a9b322))
* **drift:** address review findings from PR [#29](https://github.com/cameronsjo/bosun/issues/29) ([a409723](https://github.com/cameronsjo/bosun/commit/a409723434d993761eee64e4f44b833a73975015))
* **drift:** include container names in drift check log entries ([c94a671](https://github.com/cameronsjo/bosun/commit/c94a6712a57d6d5f32aa610afb04d775a20c831b)), closes [#61](https://github.com/cameronsjo/bosun/issues/61)
* **lint:** add nolint directives for deprecated Docker SDK types ([ff1dc4e](https://github.com/cameronsjo/bosun/commit/ff1dc4e740b6a3a07609f91540f6e606183dfb39))
* **lint:** fix all remaining errcheck issues in webhook.go ([bf8f3f7](https://github.com/cameronsjo/bosun/commit/bf8f3f7c4ea3ec8cd9e35a452eeaea2814b7e66d))
* **lint:** fix remaining cmd.Help errcheck issues ([3a0b94d](https://github.com/cameronsjo/bosun/commit/3a0b94dae9ab304954ba092b701fb81af315f91a))
* **lint:** remove unused completeProvisionNames function ([e5e27e6](https://github.com/cameronsjo/bosun/commit/e5e27e6f6daa7d1ee51e199687c71a295e1e7f86))
* **lint:** resolve all remaining errcheck issues ([4c618df](https://github.com/cameronsjo/bosun/commit/4c618dfc98877de1035f8ff61bd6f7902cee6119))
* **lint:** resolve errcheck and unused function lint errors ([7fc9e37](https://github.com/cameronsjo/bosun/commit/7fc9e373912dabeb613479c0a94859c1efeeaf0d))
* **lint:** resolve errcheck in drift command and daemon startup ([a1bbe25](https://github.com/cameronsjo/bosun/commit/a1bbe25068d86263c5915c5d77421013657298fb))
* **lint:** resolve errcheck issues in daemon package ([28b0f7b](https://github.com/cameronsjo/bosun/commit/28b0f7b6bd3295e4fd79fe6fb7ba0189260dbfab))
* **lint:** resolve errcheck violations and add local lint targets ([7c61406](https://github.com/cameronsjo/bosun/commit/7c614064aa4288a9876be81a482460378f92903d))
* **lint:** resolve golangci-lint issues ([6d2f03b](https://github.com/cameronsjo/bosun/commit/6d2f03b696dc2c52231b88ee87ede049ae423ab5))
* **lint:** resolve remaining errcheck issues ([87507d4](https://github.com/cameronsjo/bosun/commit/87507d45555ad2ef1f0ea6f56507a0b8aa97d9a3))
* **lint:** resolve remaining errcheck issues ([a5bc3a2](https://github.com/cameronsjo/bosun/commit/a5bc3a275cb14b0a897563fcbc7d6ca5385f1f07))
* **lock:** implement proper Windows file locking with LockFileEx ([a21df66](https://github.com/cameronsjo/bosun/commit/a21df6684bf0ba407deafeef2608c878ecb19b92))
* **log:** address CodeRabbit review feedback ([18af41b](https://github.com/cameronsjo/bosun/commit/18af41b89ae1634cb6a18879d148a10d1789c385))
* **log:** address CodeRabbit round 2 review feedback ([0f378a8](https://github.com/cameronsjo/bosun/commit/0f378a80ab6dfa02910b6c859bf85f09bf5af538))
* **log:** complete ComponentCtx migration for remaining call sites ([6e8d510](https://github.com/cameronsjo/bosun/commit/6e8d51076e1a7bdfdf72f818ef5b092f99c03d49))
* **logging:** add structured logging to remote deploy ops and replace ui.* in daemon paths ([27d492f](https://github.com/cameronsjo/bosun/commit/27d492f09bb275f0dc7f14ae62c171e6e3f811f6))
* **logging:** address CodeRabbit review feedback across 13 files ([cc03511](https://github.com/cameronsjo/bosun/commit/cc035118a8bfcf737c79cc8f2f0a25efe8832896))
* **logging:** address CodeRabbit review round 2 ([c8bef3d](https://github.com/cameronsjo/bosun/commit/c8bef3dc8bf8ba4b3dadd123ccdc7bf0eb71461e))
* **logging:** replace ui.* with structured logging in daemon audit middleware and add retry logging ([fc3565f](https://github.com/cameronsjo/bosun/commit/fc3565f7451f03c5f340b9d8525acdbd40f17b08))
* **log:** use FromContext to avoid zerolog key duplication ([170915e](https://github.com/cameronsjo/bosun/commit/170915e45a7e1fcece598355c5d4a9e0d3c572db))
* **observability:** add structured logging to drift detection pipeline ([f0bbdca](https://github.com/cameronsjo/bosun/commit/f0bbdcaf14fb0dce67d3c3ef0adfc4fa01b010d5))
* **openspec:** use SHALL in Drift Alerts requirement description ([6f969d7](https://github.com/cameronsjo/bosun/commit/6f969d7b0860f8b2d127bfd312ac242a7cc7417e))
* **reconcile:** address CodeRabbit findings on atomic deploy ([c8c8e05](https://github.com/cameronsjo/bosun/commit/c8c8e05d570c403c2a8e7f3267b1f5384aac6f64))
* **reconcile:** address CodeRabbit review feedback ([1469ed9](https://github.com/cameronsjo/bosun/commit/1469ed9a0cbef90ed78e609b3d27eecac0efd194))
* **reconcile:** address CodeRabbit review findings for restart breaker ([9321408](https://github.com/cameronsjo/bosun/commit/93214081eb2d8b736751f1ea8b99f70cfafce9c1))
* **reconcile:** alert on all pipeline failure stages with on_failure/on_success gates ([#95](https://github.com/cameronsjo/bosun/issues/95)) ([3974504](https://github.com/cameronsjo/bosun/commit/39745046a602aa2a6fc9c2b1cc70c32d4bf01483))
* **reconcile:** classify compose failures to tolerate unhealthy containers ([#92](https://github.com/cameronsjo/bosun/issues/92)) ([d73332e](https://github.com/cameronsjo/bosun/commit/d73332edceae9141ae257f5fcd2e4018f0062c34))
* **reconcile:** deploy all compose files, not just core.yml ([98d470e](https://github.com/cameronsjo/bosun/commit/98d470e1846f00b00b6d5a6c55860ae88b5e0d98))
* **reconcile:** fire post-sync hooks when DiffFiles fails on shallow repo ([a5757eb](https://github.com/cameronsjo/bosun/commit/a5757ebe86e6fbc3f8ad6c4e86fe7822eddc0074)), closes [#55](https://github.com/cameronsjo/bosun/issues/55)
* **reconcile:** make compose up timeout configurable via BOSUN_COMPOSE_UP_TIMEOUT ([b3e0b8a](https://github.com/cameronsjo/bosun/commit/b3e0b8a7906efe4e7b00aa7b875c1be3ef5d652f)), closes [#83](https://github.com/cameronsjo/bosun/issues/83)
* **reconcile:** override go-git DefaultAuthBuilder for SSH without agent ([4b0b831](https://github.com/cameronsjo/bosun/commit/4b0b83192ed92d74c672fe2bbdd116e263748ff7))
* **reconcile:** post-sync hooks regression + deploy_paths allowlist ([fa922da](https://github.com/cameronsjo/bosun/commit/fa922dabb4e7186b12b92bd05bbd442d87ced364))
* **reconcile:** reload bosun.yaml from repo after git pull ([2e55bc2](https://github.com/cameronsjo/bosun/commit/2e55bc268f78dabf59ea3c559148c3a78a55ef42))
* **reconcile:** remove --wait from compose up, add unhealthy container alerts ([91bd3bb](https://github.com/cameronsjo/bosun/commit/91bd3bb8798d8e976e436f9fd0f8482c1ac41c70))
* **reconcile:** skip permission test when running as root ([7aac83b](https://github.com/cameronsjo/bosun/commit/7aac83b2fc5dd488caeab00a72e2fc4230acf971))
* **reconcile:** use atomic rename-aside pattern in DeployLocal ([ebc918c](https://github.com/cameronsjo/bosun/commit/ebc918cfdbb42cb4ea1751649bdec6dde5b56c29))
* **reconcile:** use atomic rename-aside pattern in DeployLocal ([e2dcf44](https://github.com/cameronsjo/bosun/commit/e2dcf444f33fbabd2836215c7acd845b5da6ea26))
* **reconcile:** use known_hosts for SSH host key verification ([f41eecd](https://github.com/cameronsjo/bosun/commit/f41eecd718bcc56d186c2826e8c229bc32b7a97f))
* **reconcile:** validate paths in template include and fromJsonFile ([50da42f](https://github.com/cameronsjo/bosun/commit/50da42f9f151f8296f727bfdc984e1eab0471115))
* **reconcile:** warn on dirty repo instead of blocking pull ([c82e91c](https://github.com/cameronsjo/bosun/commit/c82e91cc6217ab4fcbe96afe20622d3025b9505d))
* **release:** fix goreleaser config and lint issues ([477102c](https://github.com/cameronsjo/bosun/commit/477102ccb5f810c4d6cd6efeb9ff4be0b751b251))
* resolve 11 bugs and code quality issues across codebase ([4c714a4](https://github.com/cameronsjo/bosun/commit/4c714a476bcc3f5b34bf9cc3ff6e39c2206a4ecd))
* resolve 3 low-hanging issues from codebase investigation ([e3cfedd](https://github.com/cameronsjo/bosun/commit/e3cfedd7e74cec0351b754cbe7dcff2e57db6960))
* resolve 3 low-hanging issues from codebase investigation ([06c2d31](https://github.com/cameronsjo/bosun/commit/06c2d31dc8023581320dfbc2be7c3ec04dde325c))
* resolve 6 just-do-it issues from backlog ([022c408](https://github.com/cameronsjo/bosun/commit/022c4083cbebf849c32d334f17e01de898e998c0))
* **retry:** address CodeRabbit findings on retry utility ([b5fef4f](https://github.com/cameronsjo/bosun/commit/b5fef4f43594c37242a68b9e55d78e580e8af0eb))
* **scripts:** harden diagram renderer per CodeRabbit review ([afe34f2](https://github.com/cameronsjo/bosun/commit/afe34f2470f4150061937ecfc7e64395baf99d1b))
* **sentry:** remove redundant io.Writer type assertion ([fca288a](https://github.com/cameronsjo/bosun/commit/fca288a839e21274cc46222af215392bab175d02))


### Performance Improvements

* **ci:** parallelize test, lint, and webui in Dagger pipeline ([26aaaa5](https://github.com/cameronsjo/bosun/commit/26aaaa5ae21e0b4636359c49b3beaa48312d61fd))

## [0.23.0](https://github.com/cameronsjo/bosun/compare/v0.22.0...v0.23.0) (2026-03-13)


### Features

* **daemon:** add subsystem breakdown to health endpoint ([f4e3aa5](https://github.com/cameronsjo/bosun/commit/f4e3aa597639e47f03a0d82d36bdf007523a8bbd))


### Bug Fixes

* **daemon:** panic recovery and template path validation ([cc4d378](https://github.com/cameronsjo/bosun/commit/cc4d37800195622c1fb1f387c856833963992694))

## [0.22.0](https://github.com/cameronsjo/bosun/compare/v0.21.0...v0.22.0) (2026-03-13)


### Features

* **alert:** add generic webhook alert provider ([2cd2ca7](https://github.com/cameronsjo/bosun/commit/2cd2ca7e88ea889b8402d48ceda99cbb46cf9028))
* **alert:** add Slack webhook alert provider ([f2f2e73](https://github.com/cameronsjo/bosun/commit/f2f2e7303905e3c030bab41fb0d8a268b1df0e17))
* **openspec:** formalize spec review workflow with Stage 1.5 gate ([9f1b827](https://github.com/cameronsjo/bosun/commit/9f1b827dd72714c8258a5d851e6542b467ce47ff))
* **retry:** add retry utility with exponential backoff and jitter ([cf45845](https://github.com/cameronsjo/bosun/commit/cf45845722cfd9b019a7eac47893cd45fb228d12))

## [0.21.0](https://github.com/cameronsjo/bosun/compare/v0.20.0...v0.21.0) (2026-03-13)


### Features

* **daemon:** replace hand-rolled metrics with Prometheus ([2cfcf14](https://github.com/cameronsjo/bosun/commit/2cfcf14efb048b826b7474f2009635c9f21f45f8))


### Bug Fixes

* **reconcile:** address CodeRabbit findings on atomic deploy ([c8c8e05](https://github.com/cameronsjo/bosun/commit/c8c8e05d570c403c2a8e7f3267b1f5384aac6f64))
* **reconcile:** use atomic rename-aside pattern in DeployLocal ([ebc918c](https://github.com/cameronsjo/bosun/commit/ebc918cfdbb42cb4ea1751649bdec6dde5b56c29))

## [0.20.0](https://github.com/cameronsjo/bosun/compare/v0.19.0...v0.20.0) (2026-03-13)


### Features

* **reconcile:** add restart circuit breaker ([b959fc3](https://github.com/cameronsjo/bosun/commit/b959fc30cc2a748be34c8df3904aac4ddc0db7ae))
* **reconcile:** add restart circuit breaker to detect crash-looping containers ([36d3ac4](https://github.com/cameronsjo/bosun/commit/36d3ac4ae302a04f30bd5b669ac83258f7874efd))


### Bug Fixes

* **reconcile:** address CodeRabbit review findings for restart breaker ([9321408](https://github.com/cameronsjo/bosun/commit/93214081eb2d8b736751f1ea8b99f70cfafce9c1))

## [0.19.0](https://github.com/cameronsjo/bosun/compare/v0.18.1...v0.19.0) (2026-03-13)


### Features

* **reconcile:** add post-deploy health verification with polling ([16a434f](https://github.com/cameronsjo/bosun/commit/16a434f2d6f50918424c3a4cd4d111df1888c5d3))


### Bug Fixes

* **daemon:** validate non-positive duration env vars for timeouts ([f288e76](https://github.com/cameronsjo/bosun/commit/f288e76a058536a4191f3d64324f336ff6932070))
* **reconcile:** make compose up timeout configurable via BOSUN_COMPOSE_UP_TIMEOUT ([b3e0b8a](https://github.com/cameronsjo/bosun/commit/b3e0b8a7906efe4e7b00aa7b875c1be3ef5d652f)), closes [#83](https://github.com/cameronsjo/bosun/issues/83)

## [0.18.1](https://github.com/cameronsjo/bosun/compare/v0.18.0...v0.18.1) (2026-03-08)


### Bug Fixes

* **reconcile:** alert on all pipeline failure stages with on_failure/on_success gates ([#95](https://github.com/cameronsjo/bosun/issues/95)) ([3974504](https://github.com/cameronsjo/bosun/commit/39745046a602aa2a6fc9c2b1cc70c32d4bf01483))

## [0.18.0](https://github.com/cameronsjo/bosun/compare/v0.17.0...v0.18.0) (2026-03-08)


### Features

* **alert:** add drift alert debounce to suppress transient flaps ([#94](https://github.com/cameronsjo/bosun/issues/94)) ([8dc2d9b](https://github.com/cameronsjo/bosun/commit/8dc2d9b85850eb279d7381bcd339a80b5e42a0f4))


### Bug Fixes

* **reconcile:** classify compose failures to tolerate unhealthy containers ([#92](https://github.com/cameronsjo/bosun/issues/92)) ([d73332e](https://github.com/cameronsjo/bosun/commit/d73332edceae9141ae257f5fcd2e4018f0062c34))

## [0.17.0](https://github.com/cameronsjo/bosun/compare/v0.16.2...v0.17.0) (2026-03-07)


### Features

* **config:** add configurable orphan container cleanup ([#93](https://github.com/cameronsjo/bosun/issues/93)) ([aa90339](https://github.com/cameronsjo/bosun/commit/aa903397397a08c75a004f19b564f14646e3b478))

## [0.16.2](https://github.com/cameronsjo/bosun/compare/v0.16.1...v0.16.2) (2026-03-07)


### Bug Fixes

* **deps:** bump go.opentelemetry.io/otel/sdk to v1.40.0 ([#103](https://github.com/cameronsjo/bosun/issues/103)) ([d5bb4a0](https://github.com/cameronsjo/bosun/commit/d5bb4a05fef822c6ff33e368099a44bc7d5bd83d))

## [0.16.1](https://github.com/cameronsjo/bosun/compare/v0.16.0...v0.16.1) (2026-03-02)


### Bug Fixes

* address CodeRabbit review and CI lint failures ([774f98b](https://github.com/cameronsjo/bosun/commit/774f98bc4032225d35ae43db6dea21cd0d5618fc))
* address CodeRabbit review round 8 findings ([f1984fe](https://github.com/cameronsjo/bosun/commit/f1984fedb9177cbf76eca9aa306203bc831dd5b4))
* **alert:** wire httptest server in severity skip test and move assertions out of handler goroutine ([fd38c96](https://github.com/cameronsjo/bosun/commit/fd38c9602259ba5e9a0336835ea0b1e7becf8ad2))

## [0.16.0](https://github.com/cameronsjo/bosun/compare/v0.15.1...v0.16.0) (2026-02-28)


### Features

* **init:** add domain prompt and Traefik config generation ([b1fe645](https://github.com/cameronsjo/bosun/commit/b1fe6452bd5baeef19dc2a461ace10974ad11583))
* **traefik:** add batteries-included security defaults (Phase 1) ([999d25d](https://github.com/cameronsjo/bosun/commit/999d25d45cf5e5803b415c05451061ffb878c669))
* **traefik:** add upgrade command and doctor diagnostics (Phase 2) ([e9b1e01](https://github.com/cameronsjo/bosun/commit/e9b1e0140aecc44e8cfb755505f87a804ba60cc7))
* **traefik:** batteries-included security defaults ([bec448c](https://github.com/cameronsjo/bosun/commit/bec448c26f02c06e363b2341ccf908d8b727b10f))


### Bug Fixes

* address CodeRabbit review feedback ([03ae721](https://github.com/cameronsjo/bosun/commit/03ae721edebb2e87886d1347998f622436b931b8))
* address CodeRabbit round 2 review feedback ([307c4b9](https://github.com/cameronsjo/bosun/commit/307c4b972fde77cd3b2292ab9bedc8d2dc8150a2))
* address CodeRabbit round 3 review feedback ([e7a57db](https://github.com/cameronsjo/bosun/commit/e7a57db548531a758204eaed4b66f4220332efa4))

## [0.15.1](https://github.com/cameronsjo/bosun/compare/v0.15.0...v0.15.1) (2026-02-28)


### Bug Fixes

* **ci:** graceful fallback when release App token is not configured ([197f460](https://github.com/cameronsjo/bosun/commit/197f46019818f015dfb683a8c3775a5c7a75ae71))
* **ci:** use GitHub App token for release PR auto-merge ([3cee031](https://github.com/cameronsjo/bosun/commit/3cee031bfdb4d9a4aba07011d66b1b26dc51f1a5))
* **daemon,tunnel:** neutralize audit log message and redact cloudflared stderr ([83c242f](https://github.com/cameronsjo/bosun/commit/83c242f9a51d6b83f77e316c5725161766603a73))
* **log:** complete ComponentCtx migration for remaining call sites ([6e8d510](https://github.com/cameronsjo/bosun/commit/6e8d51076e1a7bdfdf72f818ef5b092f99c03d49))

## [0.15.0](https://github.com/cameronsjo/bosun/compare/v0.14.0...v0.15.0) (2026-02-25)


### Features

* **logging:** add structured logging across reconcile, daemon, and drift ([67b1a44](https://github.com/cameronsjo/bosun/commit/67b1a4445caae3ebf8cdf94caa1b673f32e9c851))

## [0.14.0](https://github.com/cameronsjo/bosun/compare/v0.13.0...v0.14.0) (2026-02-25)


### Features

* **daemon:** add structured logging to API handlers and TCP auth ([8ca9409](https://github.com/cameronsjo/bosun/commit/8ca940926112c1628664b05d9f1f088633251c44))
* **log:** add ComponentCtx for context-aware logger construction ([cacb01e](https://github.com/cameronsjo/bosun/commit/cacb01e2fa9489f41f6fde23d9c1782a5d7492de))
* **log:** adopt context-aware logger across codebase ([664f795](https://github.com/cameronsjo/bosun/commit/664f79538de70019415dfbd33b70c2d70ec61eb1))
* **log:** adopt context-aware logger across codebase ([#63](https://github.com/cameronsjo/bosun/issues/63)) ([664f795](https://github.com/cameronsjo/bosun/commit/664f79538de70019415dfbd33b70c2d70ec61eb1))
* **log:** enrich context at pipeline entry points and migrate sub-operations ([832fa8c](https://github.com/cameronsjo/bosun/commit/832fa8c1c4adee155d04a5fc5dcaebea77860aa7))
* **log:** migrate docker client and add retry logging ([98d2200](https://github.com/cameronsjo/bosun/commit/98d220059489932743d2c949f324835fb3c7a732))
* **tunnel:** add structured logging to cloudflare and tailscale providers ([bcc1724](https://github.com/cameronsjo/bosun/commit/bcc1724a937efd5051453d9cd1b7a824da102a9c))


### Bug Fixes

* **log:** address CodeRabbit review feedback ([18af41b](https://github.com/cameronsjo/bosun/commit/18af41b89ae1634cb6a18879d148a10d1789c385))
* **log:** address CodeRabbit round 2 review feedback ([0f378a8](https://github.com/cameronsjo/bosun/commit/0f378a80ab6dfa02910b6c859bf85f09bf5af538))
* **log:** use FromContext to avoid zerolog key duplication ([170915e](https://github.com/cameronsjo/bosun/commit/170915e45a7e1fcece598355c5d4a9e0d3c572db))

## [0.13.0](https://github.com/cameronsjo/bosun/compare/v0.12.1...v0.13.0) (2026-02-23)


### Features

* **reconcile:** add deploy_paths allowlist for path-aware deploy skipping ([03191a8](https://github.com/cameronsjo/bosun/commit/03191a8319e6fc7617baf7196b75c804669fef76)), closes [#56](https://github.com/cameronsjo/bosun/issues/56)


### Bug Fixes

* **reconcile:** address CodeRabbit review feedback ([1469ed9](https://github.com/cameronsjo/bosun/commit/1469ed9a0cbef90ed78e609b3d27eecac0efd194))
* **reconcile:** fire post-sync hooks when DiffFiles fails on shallow repo ([a5757eb](https://github.com/cameronsjo/bosun/commit/a5757ebe86e6fbc3f8ad6c4e86fe7822eddc0074)), closes [#55](https://github.com/cameronsjo/bosun/issues/55)
* **reconcile:** post-sync hooks regression + deploy_paths allowlist ([fa922da](https://github.com/cameronsjo/bosun/commit/fa922dabb4e7186b12b92bd05bbd442d87ced364))

## [0.12.1](https://github.com/cameronsjo/bosun/compare/v0.12.0...v0.12.1) (2026-02-23)


### Bug Fixes

* **reconcile:** reload bosun.yaml from repo after git pull ([2e55bc2](https://github.com/cameronsjo/bosun/commit/2e55bc268f78dabf59ea3c559148c3a78a55ef42))

## [0.12.0](https://github.com/cameronsjo/bosun/compare/v0.11.0...v0.12.0) (2026-02-23)


### Features

* **reconcile:** add content-hash file sync to skip unchanged writes ([6577383](https://github.com/cameronsjo/bosun/commit/6577383fa2e0dc91d1fe630496218f5d75da001d))

## [0.11.0](https://github.com/cameronsjo/bosun/compare/v0.10.0...v0.11.0) (2026-02-23)


### Features

* apply essentials scaffold ([e877efb](https://github.com/cameronsjo/bosun/commit/e877efb809c9925f50b02f81a36d1ccd149e1127))

## [0.10.0](https://github.com/cameronsjo/bosun/compare/v0.9.0...v0.10.0) (2026-02-23)


### Features

* **daemon:** add drift alert deduplication with per-item cooldown ([6efc0e6](https://github.com/cameronsjo/bosun/commit/6efc0e6b155adbcff4f38598aeb988bf3cf1ead7))

## [0.9.0](https://github.com/cameronsjo/bosun/compare/v0.8.0...v0.9.0) (2026-02-23)


### Features

* **mascot:** add bosun mascot with transparent PNG pipeline ([7e489f6](https://github.com/cameronsjo/bosun/commit/7e489f66086415fadaadc1b940d273e10763cca2))

## [0.8.0](https://github.com/cameronsjo/bosun/compare/v0.7.3...v0.8.0) (2026-02-22)


### Features

* **reconcile:** add post-sync hook delay controls ([002fb99](https://github.com/cameronsjo/bosun/commit/002fb99a30b39f6cf1068c95b890798926a9335d))
* **reconcile:** add post-sync hook delay controls ([7c51f75](https://github.com/cameronsjo/bosun/commit/7c51f759b614e37599399e20d77b540a083e9aac))

## [0.7.3](https://github.com/cameronsjo/bosun/compare/v0.7.2...v0.7.3) (2026-02-22)


### Bug Fixes

* **reconcile:** warn on dirty repo instead of blocking pull ([c82e91c](https://github.com/cameronsjo/bosun/commit/c82e91cc6217ab4fcbe96afe20622d3025b9505d))

## [0.7.2](https://github.com/cameronsjo/bosun/compare/v0.7.1...v0.7.2) (2026-02-22)


### Bug Fixes

* **daemon:** load post_sync_hooks from bosun.yaml in ConfigFromEnv ([2e1a952](https://github.com/cameronsjo/bosun/commit/2e1a952df6f499d61e6df93d1beba7ae4ae2ec6b)), closes [#49](https://github.com/cameronsjo/bosun/issues/49)

## [0.7.1](https://github.com/cameronsjo/bosun/compare/v0.7.0...v0.7.1) (2026-02-22)


### Bug Fixes

* **deps:** upgrade go-git and edwards25519 to patch security vulnerabilities ([6b785c5](https://github.com/cameronsjo/bosun/commit/6b785c5dff8e6a87dd4826efac1caa45df7b8e1f))

## [0.7.0](https://github.com/cameronsjo/bosun/compare/v0.6.1...v0.7.0) (2026-02-22)


### Features

* **config:** add post_sync_hooks to bosun.yaml config surface ([0396d60](https://github.com/cameronsjo/bosun/commit/0396d607abe2889c619a08b2932621c31611b9cd)), closes [#38](https://github.com/cameronsjo/bosun/issues/38)

## [0.6.1](https://github.com/cameronsjo/bosun/compare/v0.6.0...v0.6.1) (2026-02-22)


### Bug Fixes

* add text language specifier to remaining code blocks in gitops comparison (MD040) ([d5ac933](https://github.com/cameronsjo/bosun/commit/d5ac9335b81bd2ea135149728d12c1058c69b9f5))
* address CodeRabbit follow-up comments from PR [#42](https://github.com/cameronsjo/bosun/issues/42) round 2 ([0694912](https://github.com/cameronsjo/bosun/commit/0694912a386de9b7036cb8db4e18b63f81b44cc5))
* address CodeRabbit PR [#42](https://github.com/cameronsjo/bosun/issues/42) review — 16 items across docs, specs, and scripts ([9e8e6ef](https://github.com/cameronsjo/bosun/commit/9e8e6ef6250bad854f241f71b23c5b3843470b37))

## [0.6.0](https://github.com/cameronsjo/bosun/compare/v0.5.0...v0.6.0) (2026-02-22)


### Features

* add deploy resilience — alert throttling, --wait removal, post-sync hooks ([7b278d7](https://github.com/cameronsjo/bosun/commit/7b278d7c840fc4be6b4d95d5eaf92d1b20959bee))
* **reconcile:** add alert throttling with exponential backoff ([f45498b](https://github.com/cameronsjo/bosun/commit/f45498be23bc02aa9baf55b8177971eb9782bcf5))
* **reconcile:** add post-sync container restart hooks ([b71f494](https://github.com/cameronsjo/bosun/commit/b71f494f32e8847768fb60b855417adcaa0c4fe6))


### Bug Fixes

* **reconcile:** remove --wait from compose up, add unhealthy container alerts ([91bd3bb](https://github.com/cameronsjo/bosun/commit/91bd3bb8798d8e976e436f9fd0f8482c1ac41c70))

## [0.5.0](https://github.com/cameronsjo/bosun/compare/v0.4.1...v0.5.0) (2026-02-21)


### Features

* add Claude Code plugin with onboarding skill ([db8bd2a](https://github.com/cameronsjo/bosun/commit/db8bd2a59a0d9ffc6a1eaf5ed4fa850a1717671c))
* **api:** add Homepage dashboard widget endpoint ([ce60071](https://github.com/cameronsjo/bosun/commit/ce60071fbc641e686a81ddb04c573a0cfe562048)), closes [#36](https://github.com/cameronsjo/bosun/issues/36)


### Bug Fixes

* **docker:** create /var/run/bosun directory in container image ([4f7a8fb](https://github.com/cameronsjo/bosun/commit/4f7a8fb3ba800ebb45977e17c907a746e103250f))

## [0.4.1](https://github.com/cameronsjo/bosun/compare/v0.4.0...v0.4.1) (2026-02-14)


### Bug Fixes

* **ci:** checkout release tag instead of HEAD for goreleaser ([d29549a](https://github.com/cameronsjo/bosun/commit/d29549af5b1d23bd11eeab94a29eb8eaeec507a7))

## [0.4.0](https://github.com/cameronsjo/bosun/compare/v0.3.1...v0.4.0) (2026-02-14)


### Features

* **ci:** add Docker image build+push to release workflow ([a57475d](https://github.com/cameronsjo/bosun/commit/a57475d6f3d3141a3e6e6ab2a5cba0d33e17358e))

## [0.3.1](https://github.com/cameronsjo/bosun/compare/v0.3.0...v0.3.1) (2026-02-14)


### Bug Fixes

* **ci:** move fromJSON out of env block to prevent template error ([5831547](https://github.com/cameronsjo/bosun/commit/58315474a81b92a681f58fd9442fbae8d7372523))

## [0.3.0](https://github.com/cameronsjo/bosun/compare/v0.2.10...v0.3.0) (2026-02-14)


### Features

* **logging:** comprehensive structured logging and fixes from code review ([c46a5af](https://github.com/cameronsjo/bosun/commit/c46a5afefad9cf4d7b88e462b30db036784b5343))
* **reconcile:** add openspec proposal for declared-vs-actual state feedback loop ([3173f28](https://github.com/cameronsjo/bosun/commit/3173f283eff3e910bf80593eaec32a783b30732e))
* **reconcile:** add state-based deploy tracking and circuit breaker ([da1f923](https://github.com/cameronsjo/bosun/commit/da1f9236509b90baa03e526ce7eb9c4ae15e339c))
* **reconcile:** add state-based deploy tracking and circuit breaker ([bf34cf2](https://github.com/cameronsjo/bosun/commit/bf34cf2519cee5d67b304eb852b1d80ac8f6d77f))
* **reconcile:** add state-based deploy tracking with circuit breaker ([#27](https://github.com/cameronsjo/bosun/issues/27)) ([da1f923](https://github.com/cameronsjo/bosun/commit/da1f9236509b90baa03e526ce7eb9c4ae15e339c))
* **reconcile:** declared-vs-actual state feedback loop with drift detection ([d11b07d](https://github.com/cameronsjo/bosun/commit/d11b07d79ec3f4160858a218f5491539d39f2e41))
* **reconcile:** implement declared-vs-actual state feedback loop ([2346c87](https://github.com/cameronsjo/bosun/commit/2346c8767578cadd5212e10f293cc91900224806))
* **sentry:** add opt-in error tracking and performance monitoring ([dd4d6f5](https://github.com/cameronsjo/bosun/commit/dd4d6f5901eaf15a2e62ff94a7ba7dc8aa386482))
* **sentry:** add opt-in error tracking and performance monitoring ([a04087f](https://github.com/cameronsjo/bosun/commit/a04087f4358d917157f01ee854e73c6463b271ca))


### Bug Fixes

* **ci:** bump minor version on feat commits pre-1.0 ([0f4bcdd](https://github.com/cameronsjo/bosun/commit/0f4bcdd85ca9c6e9ae4cd9b198ebf53305eca5c3))
* **ci:** increase max-turns and add timeout for code review ([5323f49](https://github.com/cameronsjo/bosun/commit/5323f49a303ad23a9156e15dc4797d9a0c670e73))
* **ci:** upgrade Claude workflow permissions to write for PRs and issues ([0b7a6ec](https://github.com/cameronsjo/bosun/commit/0b7a6ecb89f6392a22f79787be71263836d0b9c3))
* **drift:** address review findings from PR [#29](https://github.com/cameronsjo/bosun/issues/29) ([a409723](https://github.com/cameronsjo/bosun/commit/a409723434d993761eee64e4f44b833a73975015))
* **lint:** resolve errcheck and unused function lint errors ([7fc9e37](https://github.com/cameronsjo/bosun/commit/7fc9e373912dabeb613479c0a94859c1efeeaf0d))
* **lint:** resolve errcheck in drift command and daemon startup ([a1bbe25](https://github.com/cameronsjo/bosun/commit/a1bbe25068d86263c5915c5d77421013657298fb))
* **lint:** resolve errcheck violations and add local lint targets ([7c61406](https://github.com/cameronsjo/bosun/commit/7c614064aa4288a9876be81a482460378f92903d))
* **lock:** implement proper Windows file locking with LockFileEx ([a21df66](https://github.com/cameronsjo/bosun/commit/a21df6684bf0ba407deafeef2608c878ecb19b92))
* **observability:** add structured logging to drift detection pipeline ([f0bbdca](https://github.com/cameronsjo/bosun/commit/f0bbdcaf14fb0dce67d3c3ef0adfc4fa01b010d5))
* **openspec:** use SHALL in Drift Alerts requirement description ([6f969d7](https://github.com/cameronsjo/bosun/commit/6f969d7b0860f8b2d127bfd312ac242a7cc7417e))
* **reconcile:** skip permission test when running as root ([7aac83b](https://github.com/cameronsjo/bosun/commit/7aac83b2fc5dd488caeab00a72e2fc4230acf971))
* **reconcile:** use known_hosts for SSH host key verification ([f41eecd](https://github.com/cameronsjo/bosun/commit/f41eecd718bcc56d186c2826e8c229bc32b7a97f))
* resolve 11 bugs and code quality issues across codebase ([4c714a4](https://github.com/cameronsjo/bosun/commit/4c714a476bcc3f5b34bf9cc3ff6e39c2206a4ecd))
* resolve 3 low-hanging issues from codebase investigation ([e3cfedd](https://github.com/cameronsjo/bosun/commit/e3cfedd7e74cec0351b754cbe7dcff2e57db6960))
* resolve 3 low-hanging issues from codebase investigation ([06c2d31](https://github.com/cameronsjo/bosun/commit/06c2d31dc8023581320dfbc2be7c3ec04dde325c))
* resolve 6 just-do-it issues from backlog ([022c408](https://github.com/cameronsjo/bosun/commit/022c4083cbebf849c32d334f17e01de898e998c0))
* **sentry:** remove redundant io.Writer type assertion ([fca288a](https://github.com/cameronsjo/bosun/commit/fca288a839e21274cc46222af215392bab175d02))


### Performance Improvements

* **ci:** parallelize test, lint, and webui in Dagger pipeline ([26aaaa5](https://github.com/cameronsjo/bosun/commit/26aaaa5ae21e0b4636359c49b3beaa48312d61fd))

## [0.2.10](https://github.com/cameronsjo/bosun/compare/v0.2.9...v0.2.10) (2026-01-30)


### Features

* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* **ci:** disable cosign signing in goreleaser ([fcdd747](https://github.com/cameronsjo/bosun/commit/fcdd7473af61ba8b2205324fdacad1cc8bcffed9))
* **ci:** disable docker builds in goreleaser ([a24a9bb](https://github.com/cameronsjo/bosun/commit/a24a9bbe5073f4f600cdec1bd3cbe4496d059eba))
* **ci:** disable SLSA attestation step ([e8c922c](https://github.com/cameronsjo/bosun/commit/e8c922cc157e09ef3a26a876085125f2e9d16fbd))
* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** remove goreleaser prefix from exec commands ([02f0e00](https://github.com/cameronsjo/bosun/commit/02f0e00c581dfbbdf0354b553c88c7e5a084a5f2))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))

## [0.2.10](https://github.com/cameronsjo/bosun/compare/v0.2.9...v0.2.10) (2026-01-30)


### Features

* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* **ci:** disable cosign signing in goreleaser ([fcdd747](https://github.com/cameronsjo/bosun/commit/fcdd7473af61ba8b2205324fdacad1cc8bcffed9))
* **ci:** disable docker builds in goreleaser ([a24a9bb](https://github.com/cameronsjo/bosun/commit/a24a9bbe5073f4f600cdec1bd3cbe4496d059eba))
* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** remove goreleaser prefix from exec commands ([02f0e00](https://github.com/cameronsjo/bosun/commit/02f0e00c581dfbbdf0354b553c88c7e5a084a5f2))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))

## [0.2.10](https://github.com/cameronsjo/bosun/compare/v0.2.9...v0.2.10) (2026-01-30)


### Features

* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* **ci:** disable cosign signing in goreleaser ([fcdd747](https://github.com/cameronsjo/bosun/commit/fcdd7473af61ba8b2205324fdacad1cc8bcffed9))
* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** remove goreleaser prefix from exec commands ([02f0e00](https://github.com/cameronsjo/bosun/commit/02f0e00c581dfbbdf0354b553c88c7e5a084a5f2))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))

## [0.2.10](https://github.com/cameronsjo/bosun/compare/v0.2.9...v0.2.10) (2026-01-30)


### Features

* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** remove goreleaser prefix from exec commands ([02f0e00](https://github.com/cameronsjo/bosun/commit/02f0e00c581dfbbdf0354b553c88c7e5a084a5f2))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))

## [0.2.10](https://github.com/cameronsjo/bosun/compare/v0.2.9...v0.2.10) (2026-01-30)


### Features

* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **ci:** use goreleaser:latest instead of non-existent v2 tag ([50d5ea7](https://github.com/cameronsjo/bosun/commit/50d5ea70ba8050dd5a5a2ff5aa7cff08263d6179))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))

## [0.2.10](https://github.com/cameronsjo/bosun/compare/v0.2.9...v0.2.10) (2026-01-30)


### Features

* **ci:** add WebUI to Dagger pipeline ([5f97f14](https://github.com/cameronsjo/bosun/commit/5f97f14b90224a59bca5c5e5026a09f10576578f))
* **ci:** convert GitHub Actions to Dagger pipelines ([7364990](https://github.com/cameronsjo/bosun/commit/736499052370ff6d688b97b321c679d48db86e96))
* **ci:** convert GitHub Actions to Dagger pipelines ([3456db2](https://github.com/cameronsjo/bosun/commit/3456db2d84bc9a94b54f5ec3bc01452a371b2a80))
* **log:** add structured logging with zerolog ([871e65a](https://github.com/cameronsjo/bosun/commit/871e65a7162833ff67f3771092043dfa3f429476))
* **log:** add structured logging with zerolog ([cfc1eee](https://github.com/cameronsjo/bosun/commit/cfc1eeee289a02c657dae12cb54d1d79dff2b3a4))
* **manifest:** add Helm-aligned chart format ([#15](https://github.com/cameronsjo/bosun/issues/15)) ([aaa8e92](https://github.com/cameronsjo/bosun/commit/aaa8e92a8411707b7bdc048a56879340be96cc2c))
* **provision:** add project_name to compose output for container namespacing ([5772529](https://github.com/cameronsjo/bosun/commit/57725291ad1f230079ea70fafdba8d65da50e20b))
* **webui:** add React dashboard with maritime theme ([4a1348a](https://github.com/cameronsjo/bosun/commit/4a1348a137b9a929a6111e909823b82302f840c1))
* **webui:** add React dashboard with maritime theme ([60d973b](https://github.com/cameronsjo/bosun/commit/60d973b9d636f18dadb770a6f9eb825aa26f9f4d))


### Bug Fixes

* **ci:** install git in test container ([c25332b](https://github.com/cameronsjo/bosun/commit/c25332b54bb4127f73ebaba90f819e2d835dd7df))
* **ci:** remove -race flag from tests (requires CGO) ([6ba452c](https://github.com/cameronsjo/bosun/commit/6ba452c18c25c92667da08b7aae261f2cb3b3c31))
* **ci:** rename CIAll to All for proper CLI naming ([5593ee8](https://github.com/cameronsjo/bosun/commit/5593ee8587f4509b768a7e37c5ae5618eb8adb37))
* **ci:** rename Platform to buildTarget to avoid Dagger conflict ([9e43a40](https://github.com/cameronsjo/bosun/commit/9e43a40a33ddf98e8320173b87bae93f574adc38))
* **ci:** use correct dagger-for-github action ([a1c481b](https://github.com/cameronsjo/bosun/commit/a1c481b54015da8010a71cab3ca8b73be6c3cd11))
* **ci:** use full semver tag for dagger-for-github action ([6dedd29](https://github.com/cameronsjo/bosun/commit/6dedd29440310f129af8082ef7e746387dcf15eb))
* **docker:** add project name to compose commands to prevent orphan containers ([242c57c](https://github.com/cameronsjo/bosun/commit/242c57cceaece9a0c373fe43a9abf0cf33ec0a29))

## [0.2.9](https://github.com/cameronsjo/bosun/compare/v0.2.8...v0.2.9) (2026-01-02)


### Features

* **manifest:** add compose overrides and network merging ([9ca81d3](https://github.com/cameronsjo/bosun/commit/9ca81d3255f5ae9e9580906591542a067abcea8f))

## [0.2.8](https://github.com/cameronsjo/bosun/compare/v0.2.7...v0.2.8) (2026-01-02)


### Bug Fixes

* **reconcile:** deploy all compose files, not just core.yml ([98d470e](https://github.com/cameronsjo/bosun/commit/98d470e1846f00b00b6d5a6c55860ae88b5e0d98))

## [0.2.7](https://github.com/cameronsjo/bosun/compare/v0.2.6...v0.2.7) (2026-01-02)


### Features

* **git:** add SSH key file support for git operations ([fb26cde](https://github.com/cameronsjo/bosun/commit/fb26cde35b9e044f46d7061a2fb36e4a9140fe86))


### Bug Fixes

* **config:** change InfraSubDir default from 'infrastructure' to '.' ([7759a86](https://github.com/cameronsjo/bosun/commit/7759a86139413a8343f6b9da2ffddfb2bc48c278))
* **reconcile:** override go-git DefaultAuthBuilder for SSH without agent ([4b0b831](https://github.com/cameronsjo/bosun/commit/4b0b83192ed92d74c672fe2bbdd116e263748ff7))

## [0.2.6](https://github.com/cameronsjo/bosun/compare/v0.2.5...v0.2.6) (2025-12-26)


### Features

* add native daemon mode with Unix socket API and webhook support ([34d05cf](https://github.com/cameronsjo/bosun/commit/34d05cf74f39ebc26d897c1265a3c4a17d27da4b))
* **cli:** add render command for local template preview ([b454313](https://github.com/cameronsjo/bosun/commit/b45431353561d943f36860918b5bd05b4badfcac))


### Bug Fixes

* **lint:** remove unused completeProvisionNames function ([e5e27e6](https://github.com/cameronsjo/bosun/commit/e5e27e6f6daa7d1ee51e199687c71a295e1e7f86))

## [0.2.5](https://github.com/cameronsjo/bosun/compare/v0.2.4...v0.2.5) (2025-12-24)


### Features

* **daemon:** add BOSUN_INFRA_DIR env var support ([84f74a3](https://github.com/cameronsjo/bosun/commit/84f74a3dc23e9d207f1310b695ce5d1f666e92dd))

## [0.2.4](https://github.com/cameronsjo/bosun/compare/v0.2.3...v0.2.4) (2025-12-24)


### Features

* **daemon:** add native daemon mode with HTTP server ([dea3ade](https://github.com/cameronsjo/bosun/commit/dea3ade4dd8395e78304aef6182a9286270d59db))
* **daemon:** add Unix socket API with multi-provider webhook support ([a43308e](https://github.com/cameronsjo/bosun/commit/a43308e6177d36a0767278d55e8557e92ed95ca6))
* **daemon:** Unix socket API with multi-provider webhooks ([6298f80](https://github.com/cameronsjo/bosun/commit/6298f80dfe3bbd2d31f1b221936cf9d6ece6dd3f))


### Bug Fixes

* **lint:** fix all remaining errcheck issues in webhook.go ([bf8f3f7](https://github.com/cameronsjo/bosun/commit/bf8f3f7c4ea3ec8cd9e35a452eeaea2814b7e66d))
* **lint:** resolve errcheck issues in daemon package ([28b0f7b](https://github.com/cameronsjo/bosun/commit/28b0f7b6bd3295e4fd79fe6fb7ba0189260dbfab))
* **lint:** resolve remaining errcheck issues ([87507d4](https://github.com/cameronsjo/bosun/commit/87507d45555ad2ef1f0ea6f56507a0b8aa97d9a3))

## [0.2.3](https://github.com/cameronsjo/bosun/compare/v0.2.2...v0.2.3) (2025-12-24)


### Bug Fixes

* **docker:** simplify Dockerfile to use bosun daemon directly ([5f291ed](https://github.com/cameronsjo/bosun/commit/5f291ed97d0776d87f9c6040713f8ec283a9b322))

## [0.2.2](https://github.com/cameronsjo/bosun/compare/v0.2.1...v0.2.2) (2025-12-24)


### Bug Fixes

* **lint:** add nolint directives for deprecated Docker SDK types ([ff1dc4e](https://github.com/cameronsjo/bosun/commit/ff1dc4e740b6a3a07609f91540f6e606183dfb39))
* **lint:** fix remaining cmd.Help errcheck issues ([3a0b94d](https://github.com/cameronsjo/bosun/commit/3a0b94dae9ab304954ba092b701fb81af315f91a))
* **lint:** resolve all remaining errcheck issues ([4c618df](https://github.com/cameronsjo/bosun/commit/4c618dfc98877de1035f8ff61bd6f7902cee6119))
* **release:** fix goreleaser config and lint issues ([477102c](https://github.com/cameronsjo/bosun/commit/477102ccb5f810c4d6cd6efeb9ff4be0b751b251))

## [0.2.1](https://github.com/cameronsjo/bosun/compare/v0.2.0...v0.2.1) (2025-12-23)


### Features

* add bosun CLI and restore ASCII diagram to README ([1081e8d](https://github.com/cameronsjo/bosun/commit/1081e8d21f6846da3a1e3c79b6fb66d588ccadcf))
* **alert:** add native alerting system with Discord, SendGrid, Twilio ([7126cf4](https://github.com/cameronsjo/bosun/commit/7126cf48303c446f4aef07dc5289cca9fc816cd7))
* **ci:** add GitHub Actions CI/CD and self-update command ([fad639d](https://github.com/cameronsjo/bosun/commit/fad639d3b8ae24a0180de303802e942e817e7bea))
* **ci:** replace manual release with release-please ([d270336](https://github.com/cameronsjo/bosun/commit/d270336e631b05eee4d7cacb0285bee72527da8e))
* **cli:** add bosun drift command for config drift detection ([f615103](https://github.com/cameronsjo/bosun/commit/f61510340678d0ffb3d69e78c83766e597d9249a))
* **cli:** add bosun log command for release history ([1287ab6](https://github.com/cameronsjo/bosun/commit/1287ab68ba256fbcd99c61b52be8cc876ae1b579))
* **cli:** add core commands and P2 features ([e43080a](https://github.com/cameronsjo/bosun/commit/e43080a3eca55f30ad0c692a483103726c134d9d))
* **cli:** add secret pirate aliases 🏴‍☠️ ([7edd376](https://github.com/cameronsjo/bosun/commit/7edd3760a8461af1690dad4076e996acf9ec52a0))
* **composer:** implement service composer for Phase 1 ([537c2f4](https://github.com/cameronsjo/bosun/commit/537c2f401ea48ddf5c8673b558b57a4c0a84fa43))
* **go:** add comprehensive tests and release config (Phases 8-9) ([c48eb42](https://github.com/cameronsjo/bosun/commit/c48eb42ae495335a746902d564cf2a393a89103d))
* **go:** implement phases 2-5 in parallel ([78d62cd](https://github.com/cameronsjo/bosun/commit/78d62cd3ca7dc7d20bfcca4b1ff07c6cccd62bf4))
* **go:** implement phases 6-7 (init, comms, reconcile) ([6761e8c](https://github.com/cameronsjo/bosun/commit/6761e8caa9fb155b02c3fd26496a202d706e12b1))
* **go:** scaffold Go CLI foundation (Phase 1) ([6d7fcf9](https://github.com/cameronsjo/bosun/commit/6d7fcf9614229661c897037428062942094e4c8b))
* initial unops scaffold ([2f1b379](https://github.com/cameronsjo/bosun/commit/2f1b3798e148a27c52e59b98a23b81cc6d12b76b))
* **lint:** add port conflict detection ([957cf9a](https://github.com/cameronsjo/bosun/commit/957cf9af19aec6b1b9d83ed50b45b13d031b3175))
* **manifest:** add 'needs' shorthand for dependencies ([5df611e](https://github.com/cameronsjo/bosun/commit/5df611e9d541858efe15d4888f7cdda521d79859))
* **mayday:** add rollback snapshots ([5b54cc2](https://github.com/cameronsjo/bosun/commit/5b54cc250e38e6afc18dc6876b0352da3314f023))
* **provision:** add values overlays for env-specific config ([e07c238](https://github.com/cameronsjo/bosun/commit/e07c238f2a20d29bcec52bc6926a463ba34e11c8))
* rebrand to bosun with Below Deck nautical theme ([3672125](https://github.com/cameronsjo/bosun/commit/3672125f66c997be1aafaa103243dacac503abd1))
* **release:** add cosign signing, SLSA attestation, and install script ([62c5da6](https://github.com/cameronsjo/bosun/commit/62c5da61f0ae97826fb3da2fd56dc33014a6442f))
* **release:** add Docker image build to goreleaser ([2dd0297](https://github.com/cameronsjo/bosun/commit/2dd02974c86fda14e699d70484d64c196b520b12))
* remove external CLI dependencies, add schema versioning ([a248732](https://github.com/cameronsjo/bosun/commit/a2487329cf264594936e09e1a6fe96491f0fcc8d))


### Bug Fixes

* address critical and high severity production issues ([b84a025](https://github.com/cameronsjo/bosun/commit/b84a025a9ab3386d562578248a597b33e41dbc17))
* address critical edge cases from security analysis ([5926c4f](https://github.com/cameronsjo/bosun/commit/5926c4f876aba2cb1ba4f808e305f5fb4cc01785))
* address low-priority edge cases and improve UX ([a99a8a9](https://github.com/cameronsjo/bosun/commit/a99a8a977759d0abd2fb839191f4f7d33bf14543))
* address medium-priority edge cases and add preflight checks ([63d4fe8](https://github.com/cameronsjo/bosun/commit/63d4fe8f401ccf455235b0a4f24cdc6be739b9b2))
* address remaining high-priority edge cases ([a05f483](https://github.com/cameronsjo/bosun/commit/a05f483cd2337dedca1e242d3c7a4f484fbcd313))
* **ci:** bootstrap release-please and increase lint timeout ([46ff5fc](https://github.com/cameronsjo/bosun/commit/46ff5fc1b620f8079b8455e8a88365c707438e49))
* **lint:** resolve golangci-lint issues ([6d2f03b](https://github.com/cameronsjo/bosun/commit/6d2f03b696dc2c52231b88ee87ede049ae423ab5))
* **lint:** resolve remaining errcheck issues ([a5bc3a2](https://github.com/cameronsjo/bosun/commit/a5bc3a275cb14b0a897563fcbc7d6ca5385f1f07))

## [Unreleased]

### Added

- **Schema versioning**: Manifests now support `apiVersion` and `kind` fields
  - `apiVersion: bosun.io/v1` for explicit version tracking
  - `kind: Provision|Stack|Service` for manifest type identification
  - New `bosun migrate` command to upgrade unversioned manifests
  - Backwards compatible - unversioned manifests work with warning
- **Manifest Phase 1**: Core renderer with provision-based service composition
  - 7 provisions: container, healthcheck, homepage, reverse-proxy, monitoring, postgres, redis
  - Variable interpolation with `${var}` syntax
  - Deep merge with proper semantics (dict merge, list replace, network union)
  - Sidecar injection for postgres/redis
  - Multi-target output: compose, traefik, gatus
- **Bosun**: GitOps orchestrator
  - Dockerfile with sops, age, webhook
  - Reconciliation script structure
  - Health check and notification scripts
- **Documentation**: 9 ADRs covering architecture decisions

### Changed

- **Template engine**: Migrated from chezmoi to native Go `text/template` with Sprig functions
  - No external binary dependency required
  - Secrets processed entirely in-memory (improved security)
  - All Sprig functions now available
  - Same Go template syntax - no breaking changes to existing templates
- Rebranded to "bosun" with Below Deck nautical theme
- Renamed conductor → bosun, composer → manifest, profiles → provisions

### Removed

- **chezmoi dependency**: Template rendering now uses built-in Go templates

## [0.1.0] - TBD

Initial release. Coming soon.
