# Migration

Moving a Dokku setup to a new server is a common reason to reach for docket. Because a recipe
already describes the desired state of a server, you can point it at a fresh host and `docket
apply` recreates the apps, config, domains, services, storage mounts, and everything else the
recipe declares. There is no source-to-destination copy: docket targets one host per run, so a
migration is modeled as "apply my recipe against the new server," not a transfer from A to B.

The important thing to understand up front is the boundary. docket recreates the declarative
**structure and configuration** of a server. It does not move the **data** - database contents,
uploaded files, DNS records, or issued TLS certificates. Those are migrated by separate steps,
covered below.

## What docket moves, and what it does not

| docket recreates from the recipe | You migrate separately |
|----------------------------------|------------------------|
| Apps (`dokku_app`) | Database / service contents |
| Config vars (`dokku_config`) | Persistent volume files |
| Domains and ports (`dokku_domains`, `dokku_ports`) | DNS records |
| Service structure (`dokku_service_create`, `dokku_service_property`, `dokku_service_expose`, `dokku_service_link`, backup schedule, `dokku_acl_service`) | letsencrypt-issued certificates |
| Storage *mounts* (`dokku_storage_mount`) | Secret values not in the recipe |
| HTTP basic auth, credentials included (`dokku_http_auth`, `dokku_http_auth_user`, `dokku_http_auth_allowed_ip`, `dokku_http_auth_domain`) | Host-level OS configuration |
| Manual certs inlined via `dokku_certs` `cert_content` / `key_content` | Datastore backup credentials and service passwords |
| Buildpacks, scheduler and proxy config | |
| SSH keys (`dokku_ssh_key`) | |
| App code (`dokku_git_sync`, `dokku_git_from_image`, `dokku_git_from_archive`) | |

For certificates, docket can carry a certificate whose PEM bytes you inline in the recipe, but
it does not migrate an existing letsencrypt issuance - you must re-issue that on the new host
once DNS points at it.

## Before you start

Provision the new server first. The integration suite runs against
[Dokku 0.38.32](getting-started.md#prerequisites). `plan` and `apply` enforce each task's own
Requirements floor, and `--ignore-version` runs a task whose floor the server is behind. Install
dokku-letsencrypt >= 0.25.2 when the recipe
uses it, plus any datastore plugins your services rely on (dokku-postgres, dokku-redis,
dokku-mysql, and so on). The [`dokku_plugin`](tasks/dokku_plugin.md) task can install third-party
plugins as part of the recipe; the base Dokku install is what you set up before docket runs.

## Step 1: Capture the old server as a recipe

Run [`docket export`](command-reference.md#docket-export) against the old server to write a recipe
plus a companion vars-file describing it:

```bash
docket export --host deploy@old-server
```

This enumerates the apps and reconstructs their declarative state. It also reconstructs any
git-installed third-party plugins into [`dokku_plugin`](tasks/dokku_plugin.md) tasks in a leading
global play; core plugins and plugins installed from a tarball or local path are omitted. Datastore
services are reconstructed into that same global play - the service itself, its exposed ports, its
backup schedule, and its dokku-acl access list - with each app's service links emitted into the
app's own play. Globally-set plugin properties are reconstructed into that global play too - for
example the scheduler-k3s bootstrap keys such as the cluster token, ingress class, and letsencrypt
emails. Sensitive values (config, the k3s token, HTTP auth password hashes, and other secrets) are
lifted into `tasks.vars.yml`; the recipe references them through inputs, so the pair is applied
together with `--vars-file`. Exported input references use the `dq` filter inside
double-quoted strings, so line breaks, quotes and backslashes in values survive
export and apply unchanged. If you already maintain a recipe as the source of truth for the old
server, skip this and use it directly.

Each app's config is exported as `dokku_config` with `state: set`, so applying it makes the
declared map the app's whole config rather than merging into whatever the new server holds. A few
keys are left out because other tasks or dokku itself own them: the `<ALIAS>_URL` values a service
link wrote (the exported `dokku_service_link` writes them again with the new server's credentials),
`NO_VHOST` (the exported `dokku_domains_toggle` sets it), and the git rev-env-var key (`GIT_REV` by
default, written again by the next build). `state: set` leaves those same keys in place on apply, so
it never removes a link another task created. A value counts as a link's when it contains the DSN of
a service linked to the app, ignoring the scheme - the same test `<service>:unlink` uses to find what
to remove, so a `DATABASE_URL` pointing at an external database is still the recipe's.

Some state cannot be read back and is left out with a warning - notably write-only credentials
(`dokku_git_auth`, datastore backup credentials, and service passwords) and datastore service data,
which you add by hand. Registry logins sit in between: dokku reports
which servers an app holds a credential for but nothing about the credential itself, so
`dokku_registry_auth` tasks are emitted with the username and password as required inputs for you
to supply at apply time. Each task's [reference page](tasks/README.md) has an Export support
section noting its limits. Those warnings mask the secrets the export read, so the log of a
migration run is safe to paste into a ticket even though the pair of files it wrote is not.
A task whose plugin the old server does not have installed - dokku-acl, for example - is not read at
all, so it adds nothing to the recipe and no warning to the log.

`tasks.vars.yml` is written `0600` on the box that produced it, which says nothing about where you
put it next: move it the way you would move a private key, and delete it once the migration is done.
If it arrives on the new server readable by anyone else, `plan` and `apply` say so before they run.

A scheduler-k3s node profile is left out for a different reason: dokku accepts a profile name that
is too long or carries uppercase, but it cannot turn the derived node-sysctls helm release name into
a legal one, so the profile is already broken on the old server. Carrying it into the recipe would
make `docket validate` reject the whole file, so it is reported by name and omitted. Recreate it on
the new server under a lowercase name of at most 26 characters, and remove the old one with a
`dokku_scheduler_k3s_profile` task using `state: absent`.

HTTP basic auth is reconstructed in full - whether it is serving, its users, allowed IPs and auth
domains. The plugin never stores a password, only its htpasswd hash, and export carries those
hashes across: each user is emitted as a `hash` referencing a value in `tasks.vars.yml`, so the new
server ends up with the same credentials working without anyone having to know the passwords behind
them. Nothing about HTTP auth needs supplying by hand.

## Step 2: Apply the recipe to the new server

Point docket at the new host and preview, then apply the exported pair:

```bash
docket plan  --host deploy@new-server --tasks tasks.yml --vars-file tasks.vars.yml
docket apply --host deploy@new-server --tasks tasks.yml --vars-file tasks.vars.yml
```

`plan` is the safe first move: it shows everything docket would create on the empty server without
changing anything. See [remote execution](remote-execution.md) for how the `--host` flag and SSH
work, including `--sudo` and host-key handling.

## Step 3: Redeploy the code

Applying the recipe creates the apps but does not carry over the running containers. Bring the
code onto the new server with whichever deploy source your recipe uses:

- [`dokku_git_sync`](tasks/dokku_git_sync.md) syncs from a git remote.
- [`dokku_git_from_image`](tasks/dokku_git_from_image.md) deploys from a Docker image.
- [`dokku_git_from_archive`](tasks/dokku_git_from_archive.md) deploys from a tarball or zip URL.

## Step 4: Move service data (outside docket)

[`dokku_service_create`](tasks/dokku_service_create.md) makes an *empty* service - on the same image
the old one was running, which export reads off the container so the new server does not silently
pick up a different major version its plugin happens to default to. Export carries the other
create-time options (`config_options`, `custom_env`, `memory`, `shm_size` and the networks) as well,
and the properties set with `<service>:set` as `dokku_service_property` tasks; only the passwords
cannot be read back and must be re-supplied.
[`dokku_service_backup`](tasks/dokku_service_backup.md) only configures the S3 backup schedule and
auth - there is no restore task. Export carries the schedule, bucket, and `use_iam` flag but not the
AWS credentials or encryption passphrase (dokku reports them only as fingerprints), so re-add those
before the schedule can run. Move the actual contents with Dokku's native export/import:

```bash
# On the old server
dokku postgres:export olddb > db.dump

# On the new server
dokku postgres:import newdb < db.dump
```

Each datastore plugin exposes its own `:export` / `:import` pair. Alternatively, restore from an
existing S3 backup on the new server.

## Step 5: Move persistent storage (outside docket)

[`dokku_storage_mount`](tasks/dokku_storage_mount.md) only wires up the mount; it does not copy the
files behind it. Copy the bytes yourself, for example with rsync:

```bash
rsync -a old-server:/var/lib/dokku/data/storage/<app>/ /var/lib/dokku/data/storage/<app>/
```

## Step 6: DNS, TLS, and cutover (outside docket)

The final steps are the network cutover, which docket does not touch:

- **DNS.** Repoint your domain's A/AAAA records at the new server's IP.
- **TLS.** Re-issue letsencrypt *after* DNS resolves to the new host. To carry a manual
  certificate instead, inline its PEM via [`dokku_certs`](tasks/dokku_certs.md) `cert_content` /
  `key_content`; docket streams those bytes to dokku over stdin, which sidesteps the caveat that
  the `cert` / `key` file-path fields must already exist on the remote host (docket does not upload
  local files).
- **Cutover.** Enable maintenance mode on the old app with
  [`dokku_maintenance`](tasks/dokku_maintenance.md), do a final data sync, flip DNS, verify the new
  server serves traffic, then decommission the old one.

## Migrating one app at a time

The steps above move a whole server at once. To move it gradually instead, export one app at a
time:

```bash
docket export --host deploy@old-server --app api
docket plan  --host deploy@new-server --tasks tasks.yml --vars-file tasks.vars.yml
docket apply --host deploy@new-server --tasks tasks.yml --vars-file tasks.vars.yml
```

The recipe holds the app and a global play with only what the app depends on: the services it
links to, the networks it and those services attach to, the storage entries it mounts, and the
plugins those need. Server-wide settings stay behind; export them on their own with
`--global-only`, review the recipe, and apply it before the first app:

```bash
docket export --host deploy@old-server --global-only --output global.yml
docket apply  --host deploy@new-server --tasks global.yml --vars-file global.vars.yml
```

The vars-file exists only when the server holds a server-wide secret, such as the scheduler-k3s
token, so drop `--vars-file` when export does not mention one. See
[exporting one app](command-reference.md#exporting-one-app) for what an app export carries. Then
move that app's data, storage and DNS (steps 3 to 6) and repeat for the next app.

A service shared by two apps lands in both apps' recipes, emitted the same way each time, so
applying the second app's recipe finds it already in place and leaves it alone. Move the service's
data with the first app that needs it. If the shared resources are already on the new server and you
want only the app, pass `--skip-dependencies`.

## See also

- [Getting started](getting-started.md) - prerequisites and your first recipe
- [Remote execution](remote-execution.md) - driving a remote server with `--host` over SSH
- [Recipes](recipes.md) - the recipe file format, plays, and multi-app recipes
- [Command reference](command-reference.md) - `plan`, `apply`, and their flags
