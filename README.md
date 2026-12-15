# Packer Plugin Proxmox
The `Proxmox` multi-component plugin can be used with HashiCorp [Packer](https://www.packer.io)
to create custom images. For the full list of available features for this plugin see [docs](docs).

This is a fork of [hashicorp/packer-plugin-proxmox](https://github.com/hashicorp/packer-plugin-proxmox),
published as `github.com/natrontech/proxmox`.

## Differences from upstream

Features this fork has and upstream does not (as of upstream `main`, December 2026):

| Feature | Options | Since |
|---|---|---|
| Build a template from a cloud image: the Proxmox node downloads the image, verifies its checksum and imports it into a disk, which is grown to `disk_size`. `proxmox-iso` needs no `boot_iso` then. Each image release is downloaded once and reused; older downloads are deleted, except the newest one, which a build falls back to while the checksum cannot be fetched. | `disks`: `import_url`, `import_checksum`, `import_storage_pool`, `import_filename`, or `import_from` for a volume already on the node | v1.6.0 |
| Pin a disk to a bus slot, for example `scsi0`. On `proxmox-clone`, a disk with the slot of a source disk grows that disk instead of adding one. | `disks`: `index` | v1.5.0 |
| QEMU guest agent settings | `qemu_guest_agent { type, disable_freeze, fstrim }` | v1.5.0 |
| Current CPU models, such as `EPYC-Genoa` and `EPYC-Turin`, and further `cpu` options after a comma | `cpu_type = "EPYC-Genoa,flags=+aes"` | v1.5.0 |
| IPv6-only VMs: the communicator falls back to the VM's IPv6 address when it has no IPv4 address | – | v1.5.0 |
| Read-only disks | `disks`: `read_only` | v1.4.0 |
| Set whether cloud-init upgrades packages on first boot of VMs cloned from the template (Proxmox `ciupgrade`) | `cloud_init_upgrade_packages` | v1.3.0 |

The disk option `skip_replication` (in the fork since v1.4.0) behaves the same as upstream's,
which is on upstream `main` since September 2026 but in no upstream release yet (latest: v1.2.4).

The fork also runs on a newer [proxmox-api-go](https://github.com/Telmate/proxmox-api-go)
(November 2026, upstream is on October 2024) and ships binaries for Linux, macOS and Windows,
unsigned by HashiCorp.


## Installation

### Using pre-built releases

#### Using the `packer init` command

Starting from version 1.7, Packer supports a new `packer init` command allowing
automatic installation of Packer plugins. Read the
[Packer documentation](https://www.packer.io/docs/commands/init) for more information.

To install this plugin, copy and paste this code into your Packer configuration .
Then, run [`packer init`](https://www.packer.io/docs/commands/init).

```hcl
packer {
  required_plugins {
    proxmox = {
      version = ">= 1.6.0"
      source  = "github.com/natrontech/proxmox"
    }
  }
}
```


#### Manual installation

You can find pre-built binary releases of the plugin [here](https://github.com/natrontech/packer-plugin-proxmox/releases).
Once you have downloaded the latest archive corresponding to your target OS,
uncompress it to retrieve the plugin binary file corresponding to your platform.
To install the plugin, please follow the Packer documentation on
[installing a plugin](https://www.packer.io/docs/extending/plugins/#installing-plugins).


### From Sources

If you prefer to build the plugin from sources, clone the GitHub repository
locally and run the command `go build` from the root
directory. Upon successful compilation, a `packer-plugin-proxmox` plugin
binary file can be found in the root directory.
To install the compiled plugin, please follow the official Packer documentation
on [installing a plugin](https://www.packer.io/docs/extending/plugins/#installing-plugins).


### Configuration

For more information on how to configure the plugin, please read the
documentation located in the [`docs/`](docs) directory.


## Contributing

* If you think you've found a bug in the code or you have a question regarding
  the usage of this software, please reach out to us by opening an issue in
  this GitHub repository.
* Contributions to this project are welcome: if you want to add a feature or a
  fix a bug, please do so by opening a Pull Request in this GitHub repository.
  In case of feature contribution, we kindly ask you to open an issue to
  discuss it beforehand.
