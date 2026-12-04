<p align="center">
  <img src="https://github.com/macaroni-os/macaroni-site/blob/master/site/static/images/logo.png">
</p>

# anise - Package Manager and Container-based Build System

The `anise` project supplies two different binaries:

* **`anise`** is the **Package Manager System (PMS)**: the client used by the users
  to search, install, upgrade and remove packages from the configured repositories.
  It has zero dependencies and it is well suitable for "from scratch" environments.

* **`anise-build`** is the **container-based build system**: the tool used to build
  the packages inside containers (it uses Docker as backend), to create the repositories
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

* it supports packages `mask` like in Funtoo/Gentoo. This is a mandatory feature to permit different
  versions of the same packages and to avoid only the major version release being installed.
  In a similar way, the same happens when there are two packages supplying the same provides but
  only one is preferred.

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
