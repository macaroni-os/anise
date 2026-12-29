<p align="center">
  <img src="https://github.com/macaroni-os/macaroni-site/blob/master/site/static/images/logo.png">
</p>

# anise - Package Manager and Container-based Build System

The `anise` project supplies two different binaries:

* **`anise`** is the **Package Manager System (PMS)**: the client used by the users
  to search, install, upgrade and remove packages from the configured repositories.
  It has zero dependencies and it is well suitable for "from scratch" environments.

* **`anise-build`** is the **container-based build system**: the tool used to build
  the packages inside containers (it uses Docker or Buildah as backend), to create the repositories
  consumed by `anise` and to manage the definition trees.

The packages built by `anise-build` and published in a repository are installed
in the target system with `anise`.

It's originally based on [luet-0.17.0](https://github.com/mudler/luet) but later totally rewritten.
It is written entirely in Golang and it has the primary scope to be used in
[Macaroni OS](https://www.macaronios.org) and having a good integration with Macaroni OS Mark.

## anise: the Package Manager

`anise` installs the packages available in the configured repositories
and tracks the installed files in the system database. It can also version
entire rootfs and enables delivery of OTA-alike updates, making it a perfect fit
for the Edge computing era and IoT embedded devices.

```bash
$> anise repo update
$> anise search ...
$> anise install ...
$> anise uninstall ...
$> anise --help
```

Some notes about `anise`:

* it uses the [tar-formers](https://github.com/geaaru/tar-formers/) library
  to manage the tar streams and to unpack the tarballs on install packages.
  On installation, it's important to ensure that the unpacked files will be synced to the filesystem
  and so the tar-formers library forces a flush and sync to the filesystem,
  this decreases the installation speed. To speed up this there is a section on the anise config that
  could be tuned based on the target system:

  ```yaml
  # ---------------------------------------------
  # Tarball flows configuration section:
  # ---------------------------------------------
  tar_flows:
  #
  #   Enable mutex for parallel creation of directories
  #   in the untar specs. Normally this field must be
  #   set to true, the default value.
  #   mutex4dir: true
  #
  #   Define the max number of open files related
  #   to a single untar operation. Be carefour on
  #   set this option with a big value to avoid
  #   'too open files' errors.
  #   In a normal system this could be also 512.
    max_openfiles: 100
  #
  #   Define the buffer size in KB to use
  #   on create files from tar content.
    copy_buffer_size: 32
  ```
  FWIS, increasing these values to 200/300 max open files and using a buffer of 128 could
  improve performance but this depends on disk speed, hardware, RAM, etc.

* manage the `subsets` feature: Permit to define subsets to choice what files extract from original package.
  This means that we could avoid splitting of a package, for example for Portage metadata, Include files, etc.
  and customize the subsets defined in the original package definition with custom options that could be
  configured from an user at runtime.

  The finalizers receive the enabled subsets, separated by a space, in the variable `ANISE_ENABLE_SUBSETS`:

  ```yaml
  install:
    - |
      case " $ANISE_ENABLE_SUBSETS " in
        *" devel "*) echo "The subset devel is enabled" ;;
      esac
  ```

* it supports `repeaters`: servers with a cache of the packages used before the urls of the repositories. See [Repeaters](#repeaters).

* it supports packages `mask` like in Funtoo/Gentoo. This is a mandatory feature to permit different
  versions of the same packages and to avoid only the major version release being installed.
  In a similar way, the same happens when there are two packages supplying the same provides but
  only one is preferred.

### Run commands in a rootfs: `anise box exec`

When the target rootfs is different from `/`, `anise` runs the finalizers of the packages inside
the rootfs through a `box`. The same feature is available for the users with the command
`anise box exec`:

```bash
# Open a shell in the rootfs
$> anise box exec --rootfs /path/rootfs --stdin -e TERM=$TERM --entrypoint /bin/bash

# Run a command: the arguments with dashes must be defined after --
$> anise box exec --rootfs /path/rootfs --entrypoint /bin/ls -- -la /etc

# Mount additional paths of the host (<path> or <source>:<target>)
$> anise box exec --rootfs /path/rootfs -m /var/cache/distfiles -m /home/user/src:/mnt/src

# Select the backend without changing the configuration
$> anise box exec --rootfs /path/rootfs --backend native
```

* Without `--rootfs` it uses `system.rootfs` of the configuration (or `--system-target`) if it's
  different from `/`, otherwise the current directory.
* The default entrypoint is `/bin/sh`. The stdin is attached only with `--stdin`.
* The variables of the host aren't passed to the command: use `-e KEY=value`.
* The changes are done directly in the rootfs.
* If the command fails `anise` exits with the same exit code, or with 128+N if the command is killed
  by the signal N. All the other errors exit with 1.

The backend is defined in the `box` section of the configuration and it's used by the finalizers too:

```yaml
box:
  # pivot|fchroot|native|buildah
  backend: native
```

| Backend | Requires | Uids of the rootfs | Different architecture | Options |
|---|---|---|---|---|
| `pivot` (default) | - | only one | only with a binfmt handler of the host | - |
| `fchroot` | [fchroot](https://pypi.org/project/fchroot/) | all | yes, with QEMU | `fchroot_opts` |
| `native` | - | all | yes, with a static QEMU | `native_opts` |
| `buildah` | [buildah](https://github.com/containers/buildah) | all | only with a binfmt handler of the host | `buildah_opts` |

* **`pivot`** uses new namespaces where only the current user is mapped, so the commands can't
  change the owner of the files to other users. The network isn't available.

* **`fchroot`** runs the external tool `fchroot`. For a different architecture it compiles a wrapper of QEMU,
  so a C compiler is needed on the host.

* **`native`** does the chroot directly in Golang, in a private mount namespace, so the mounts are always
  removed at the end of the command. If the host hasn't a usable binfmt handler for the architecture
  of the rootfs, the static QEMU binary of the host is registered only for the box: nothing
  is copied in the rootfs, but the kernel >= 6.7 is needed. The file `/etc/resolv.conf` of the rootfs
  is replaced with the file of the host. The architecture is detected from the command to run or from the
  shell of the rootfs: when they aren't available, or when the rootfs contains the binaries of more
  architectures, define it with the option `arch` or with `box exec --arch`. The option `mounts` defines additional paths to mount for the finalizers
  and for `box exec`, where they are added to the paths of the option `-m`:

  ```yaml
  box:
    backend: native
    native_opts:
      # amd64|386|arm64|arm|riscv64|ppc|ppc64|ppc64le (default: detected)
      arch: arm64
      # <path> or <source>:<target>
      mounts:
        - /var/cache/distfiles
        - /home/user/src:/mnt/src
  ```

* **`buildah`** mounts the rootfs over an empty container and uses `buildah run`. It supplies more isolation:
  by default the commands run with reduced capabilities. The options of `buildah run` could be
  added in the configuration and are used for the finalizers too:

  ```yaml
  box:
    backend: buildah
    buildah_opts:
      # oci|rootless|chroot
      isolation: chroot
      args:
        - "--cap-add=all"
        - "--volume=/var/cache/distfiles:/mnt/distfiles:ro"
  ```

The `fchroot`, `native` and `buildah` backends require root or the `--rootless` option, that runs `anise` as normal user
inside a user namespace. It needs `newuidmap`, `newgidmap` and the ranges of the user in `/etc/subuid`
and `/etc/subgid`. In this mode the default backend is `native`:

```bash
$> anise install --rootless --system-target /path/rootfs category/package
$> anise box exec --rootless --rootfs /path/rootfs --entrypoint /bin/bash --stdin
```

All the available options are described in [contrib/config/anise.yaml](contrib/config/anise.yaml).

## anise-build: the Container-based Build System

`anise-build` builds the packages from one or more definition trees. Every package is defined
with a simple YAML notation (`definition.yaml` for the package metadata and `build.yaml`
for the build steps) and it's built inside containers, starting from a base image
or from the images of its dependencies. As it is based on containers, it can be also used
to build stages for Linux From Scratch installations and it can build and track updates
for those systems.

```bash
# Generate the indexes of the trees
$> anise-build tree genidx -t ./tree

# Build a package and its dependencies
$> anise-build build -t ./tree --destination ./build category/package

# Build all the packages of the first tree
$> anise-build build -t ./tree -t ./tree-deps --all --destination ./build

# Create the repository used by anise
$> anise-build create-repo -t ./tree --packages ./build --output ./build \
     --name myrepo --type http --urls https://myrepo.example.com

$> anise-build --help
```

### Backends

The backend is selected with the option `--backend`:

* **`docker`** (default): it uses the docker daemon.

* **`buildah`**: it uses [buildah](https://github.com/containers/buildah), without a daemon and also as normal user
  (see [Build as normal user](#build-as-normal-user)).

```bash
$> anise-build build --backend buildah -t ./tree --destination ./build category/package
```

The two backends use the same hashes and images in the same format: the images pushed by a backend
could be pulled from the other. With `buildah`:

* the rootfs of the `requires` are merged in a single layer: a file available in more requires
  is written only one time and, like with docker, the last require wins.

* the packages are created directly from the filesystem of the container: the files are read, compressed and
  written in the package tarball as a stream, without a temporary copy of the files or of the tarball.

* the option `--backend-args` supplies the options of `buildah build`.

* a registry without TLS must be defined as `insecure` in the file `registries.conf`.

| | `docker` | `buildah` |
|---|---|---|
| Daemon | required, local or remote (`DOCKER_HOST`) | not required, only local |
| Normal user | with the access to the daemon | yes, in an user namespace |
| `requires` | a layer for every require | a single layer, without duplicated files |
| Creation of the package | from the stream of `docker export` or `docker cp` | directly from the filesystem of the container |
| Hashes and tags of the images | same | same |
| Cache of the single steps | yes | only with `--backend-args=--layers` |

#### Build as normal user

With `buildah` a normal user can create packages with files of root and of other users: `anise-build` executes
itself again with `buildah unshare` and in this user namespace the user is root. The directory with the sources
under the `--destination` and the tarballs are of the user, but the files inside the packages have the owners
defined in the container.

* It needs the commands `newuidmap` and `newgidmap` and the ranges of the user in `/etc/subuid` and `/etc/subgid`.
  Without the ranges only one uid is available and the build fails when a file of another user or group is created,
  also on extracting the base image:

```
myuser:200000:65536
```

* The uids and gids of the files must be available in the range: with 65536 ids the max value is 65535.

* The device nodes can't be created in an user namespace: these packages must be built by root.

* If the runtime (`runc` or `crun`) can't start the container, for example with the error
  `error mounting "proc"` when the build is executed inside another container, use the `chroot` isolation:

```bash
$> BUILDAH_ISOLATION=chroot anise-build build --backend buildah -t ./tree --destination ./build category/package
```

#### Performance

The times below are **only indicative**: they depend on the disk, the CPU, the storage driver and the packages.
They must be measured again on different hardware before choosing a backend.

The test builds three packages with 5000 files each (43-56 MB) and a package that requires all of them,
with the overlay driver, `gzip` compression and without cache. The values are the median of 4 runs:

| Phase | `docker` | `buildah` |
|---|---|---|
| Builder images of the three packages | 25.9 s | 5.7 s |
| Steps and creation of the three packages | 39.5 s | 18.1 s |
| Merge of the `requires` | 40.0 s | 16.7 s |
| Steps and creation of the last package | 12.7 s | 2.5 s |
| **Total** (min-max) | **117.6 s** (114-127) | **45.1 s** (42-49) |

NOTE: The docker daemon was on another host with the same number of CPUs (8) and a network latency of 0.1 ms,
buildah was on the local host. The disks could be different, so a part of the difference could be related
to the hardware and not to the backend.

## Install

To install `anise`, you can grab a release on the [Release page](https://github.com/macaroni-os/anise/releases) or to install it in your system:

```bash
$> curl https://raw.githubusercontent.com/macaroni-os/anise/refs/heads/geaaru/contrib/config/get_anise_root.sh | sh
$> anise search ...
$> anise install ..
$> anise --help
```

## Build from source

```bash
$ git clone https://github.com/macaroni-os/anise.git
$ cd anise
# Build anise (the package manager)
$ make build
# Build anise-build (the build system) in anise-build/anise-build
$ make build-build
```

## Documentation

Will be soon integrated with Macaroni OS documentation.

## License

Anise is distributed under the terms of GPLv3, check out the LICENSE file.

## Repeaters

`anise-repeater` is a cache server for the packages used by your installations. It reduces the
bandwidth used from the CDN and speeds up the installations executed periodically (for example on CI/CD).

```
anise --- https + X-Anise-* headers ---> anise-repeater --- https ---> repository
  |                                                                       ^
  +------------- repository.yaml (strict validation), fallback -----------+
```

Start the server with a self-signed certificate:

```bash
$> anise-repeater gencert --host myserver1.local --cert /etc/anise/repeater.crt --key /etc/anise/repeater.key
sha256:6b1f...
$> anise-repeater serve --config /etc/anise/repeater.yaml
```

and define it in the `anise.yaml` of the clients:

```yaml
repeaters:
  - name: "myserver1"
    enable: true
    url: "https://myserver1.local:8443"
    # Names of the repositories that use the repeater, "*" for all
    repositories:
      - "macaroni-*"
    tls:
      fingerprint: "sha256:6b1f..."
```

**Identity of the repeater.** It's verified through the fingerprint of its public key, a CA (`tls.ca`) or the
CAs of the system. The repeater could identify the clients with a certificate (`tls.client_ca`) or a token.

**Certificates created with openssl.** The command `gencert` isn't mandatory: the repeater accepts every
certificate and private key in PEM format. The key must be without password (`-nodes`).

A self-signed certificate, verified by the clients with `tls.fingerprint`:

```bash
$> openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
     -subj "/CN=myserver1.local" -addext "subjectAltName=DNS:myserver1.local,IP:192.168.1.10" \
     -keyout /etc/anise/repeater.key -out /etc/anise/repeater.crt
$> anise-repeater fingerprint /etc/anise/repeater.crt
sha256:6b1f...
```

A certificate signed by your CA, verified by the clients with `tls.ca`. With more repeaters the clients need only
the certificate of the CA:

```bash
# Create the CA
$> openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
     -subj "/CN=Anise CA" -keyout ca.key -out ca.crt

# Create the certificate of the repeater
$> openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
     -subj "/CN=myserver1.local" -keyout repeater.key -out repeater.csr
$> printf 'subjectAltName=DNS:myserver1.local,IP:192.168.1.10\nextendedKeyUsage=serverAuth\n' > repeater.ext
$> openssl x509 -req -in repeater.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 825 \
     -extfile repeater.ext -out repeater.crt
```

```yaml
    tls:
      ca: "/etc/anise/repeater-ca.crt"
```

The certificates of the clients are created in the same way with `extendedKeyUsage=clientAuth`: define the CA in
the option `tls.client_ca` of the repeater and the options `tls.cert` and `tls.key` in the clients.

* With `tls.ca` the host or the IP of the `url` must be available in the `subjectAltName`: the `CN` is ignored.
* The fingerprint is of the public key and it's different from the value of `openssl x509 -fingerprint`. It doesn't
  change if the certificate is renewed with the same key.
* With only `tls.fingerprint` the expiration and the host of the certificate aren't checked.
* With an intermediate CA the file of `tls.cert` must contain the certificate of the repeater followed by the
  certificate of the intermediate CA.

**Validation of the files:**

| `validation` | `repository.yaml` from | Files without checksum from | A malicious repeater could alter the packages |
|---|---|---|---|
| `strict` (default) | repository | repository | no |
| `relaxed` | repeater | repeater | yes, it's trusted like the repository |

With `strict` the checksums of the trees and of the packages come from the repository: also with
`tls.insecure_skip_verify` a file altered is refused and retrieved from the repository. The `relaxed` validation
works without access to the repository and always requires a verified identity of the repeater.

**Cache of the packages only.** With `only_packages: true` the client uses the repeater only for the packages and
their extra metadata and verifies them with the checksums received from the repository. All the other files are always
retrieved from the urls of the repository, also with the `relaxed` validation:

| `only_packages` | `validation` | `repository.yaml` | Trees | Packages and extra metadata | Without checksum |
|---|---|---|---|---|---|
| `false` (default) | `strict` (default) | repository | repeater | repeater | repository |
| `false` | `relaxed` | repeater | repeater | repeater | repeater |
| `true` | `strict` or `relaxed` | repository | repository | repeater | repository |

The extra metadata (`*.extra-metadata.json.zstd`) are used by `anise security check-package` to check the installed
files. `anise-build build` writes their checksums in the field `extra_metadata_checksums` of the `metadata.yaml` of the
package and `create-repo` adds them to the tree. The packages built with a previous version don't have this field: they
are in the last column of the table until a new build and `check-package` prints a warning because the integrity of
their extra metadata isn't verified. A local file with a different checksum is downloaded again.

**How `anise` retrieves a file.** The repeaters are used only for the repositories with type `http`. For every file:

1. A package already available in the local cache is used without requests.
2. The enabled repeaters are tried in the order of the `anise.yaml`. A repeater is skipped if:
   * its configuration isn't valid (a warning is printed one time);
   * the file is without checksum and the `validation` is `strict`;
   * `only_packages` is enabled and the file isn't a package or its extra metadata with a checksum;
   * the name of the repository isn't in its `repositories`. The option is mandatory, accepts wildcards and
     with `*` all the repositories use the repeater;
   * it's down.
3. The checksums of the received file are verified. If they are different the file is discarded and it's tried the
   next repeater.
4. If no repeater supplies the file, it's retrieved from the urls of the repository and verified in the same way.

A sync downloads the `repository.yaml`, that contains the checksums of the trees. The trees contain the checksums of
the packages: with `strict` only the first file is always retrieved from the repository.

| Problem with the repeater | Behavior of `anise` |
|---|---|
| Not reachable or identity not verified | warning, the repeater isn't used until the end of the command |
| File not in the cache (`ABSENT`) or answer with an error code | next repeater only for this file |
| No data for `timeout` seconds | next repeater only for this file |
| Checksum different | warning, next repeater only for this file |

There aren't retries on the same repeater and its redirects are refused. A download fails only if a valid file isn't
available from the urls of the repository too.

**Protocol.** The repeater receives the name of the repository (`X-Anise-Repository`), its urls
(`X-Anise-Upstream`) and the expected checksums (`X-Anise-Checksum`). Every repository of the `repeater.yaml` has
its TTL and could use a different url (`target`), for example an internal mirror. The credentials of the
repositories are never sent: the repeater uses the credentials of its configuration.

**Mode of the repeater:**

| `mode` | File not available in the cache | The cache is filled by |
|---|---|---|
| `active` (default) | retrieved from the repository and sent to the client during the download | clients and loader |
| `passive` | error `404` with `X-Anise-Cache: ABSENT`, anise uses the urls of the repository | loader |

The packages are loaded with `anise-repeaters-loader`:

```bash
$> anise search --installed . | anise-repeaters-loader --to myserver1 --to myserver2
```

The loader sends only the list of the files: the repeaters download them from the repositories. With the mode
`passive` the expired files must be loaded again: use `ttl: "0"` to maintain them.

**Repositories not defined in the `repeater.yaml`.** The requests are refused. With `use_client_upstream: true` the
repeater uses the url received from the client. Permit the access only to your clients with `auth.tokens`, `acl` or
`tls.client_ca`: they could retrieve files from every url reachable by the repeater.

**Permissions.** They are checked in this order: IP of the client (`acl`), token, `acl` of the repository.

| Operation | Token | Without the option |
|---|---|---|
| `download` | `auth.tokens` or `auth.loader_tokens` | permitted to all |
| `prefetch` | `auth.loader_tokens` | same permissions of the download |
| `admin` | `auth.admin_tokens` | disabled |

**API of the files:**

| API | Used by | Answer |
|---|---|---|
| `GET /v1/files/<file>` | `anise` | the content of the file |
| `POST /v1/prefetch/<file>` | `anise-repeaters-loader` | without content, at the end of the download in the cache |
| `GET /v1/health` | monitoring, load balancers | `ok` |

* `/v1/files/` and `/v1/prefetch/` require the headers `X-Anise-Repository` and `X-Anise-Upstream` (one for every
  url, max 16). The header `X-Anise-Checksum` (`sha256=<hex>,blake2b=<hex>`) is optional.

* `/v1/prefetch/` retrieves the missing files also with the mode `passive`.

* `/v1/health` checks only that the server is running, not the repositories or the disk. It doesn't use tokens and
  `acl`, but with `tls.client_ca` the certificate of the client is required.

The header `X-Anise-Cache` of the answer contains the status of the file:

| `X-Anise-Cache` | Description |
|---|---|
| `HIT` | available in the cache |
| `MISS` | retrieved from the repository |
| `STALE` | expired and not refreshed, but with the checksum requested by the client |
| `ABSENT` | not available in the cache of a `passive` repeater (code `404`) |

| Code | Description |
|---|---|
| `400` | invalid name of the file or invalid headers |
| `401` | missing or invalid token |
| `403` | address not permitted or repository not defined in the `repeater.yaml` |
| `404` | file not available in the repository or in the cache (`ABSENT`) |
| `409` | the file of the repository has a different checksum |
| `502` | error on retrieve the file from the repository |

With every error `anise` tries the next repeater and then the urls of the repository.

```bash
$> curl --cacert /etc/anise/repeater.crt https://myserver1.local:8443/v1/health
ok
$> curl --cacert /etc/anise/repeater.crt -H "Authorization: Bearer mytoken" \
     -H "X-Anise-Repository: macaroni-commons" -H "X-Anise-Upstream: https://cdn.mydomain.org/macaroni" \
     -O https://myserver1.local:8443/v1/files/repository.yaml
```

**Clean of the cache.** The flush removes the files that describe the version of a repository (`repository.yaml`,
`tree.tar.zst`, `compilertree.tar.zst`, etc.) and maintains the packages with their extra metadata. The purge removes all the files.

| API | `anise-repeaters-loader` | Description |
|---|---|---|
| `POST /v1/repositories/<name>/flush` | `flush-version <name>` | Flush of a repository |
| `POST /v1/repositories/flush` | `flush-version --all` | Flush of all the repositories |
| `DELETE /v1/repositories/<name>` | `purge <name>` | Purge of a repository |
| `DELETE /v1/repositories` | `purge --all` | Purge of the cache |

```bash
$> anise-repeaters-loader flush-version --to https://myserver1.local:8443 --fingerprint sha256:6b1f... \
     --token myadmintoken macaroni-commons
```

`--to` accepts also the name of a repeater of the `anise.yaml`. The token could be defined also with the env
`ANISE_REPEATER_TOKEN`, not visible in the list of the processes.

See [repeater.yaml](contrib/config/repeater.yaml) and [anise.yaml](contrib/config/anise.yaml) for all the options.
