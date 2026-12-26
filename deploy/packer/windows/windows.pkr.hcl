# Builds the template of igloos that are Windows desktops (spec §12.7, §12.18),
# with HashiCorp's Proxmox plugin: Windows from the firm's own installer image,
# then the programs of setup.ps1, Microsoft's updates and Sysprep.
#
# "iglu-admin template build --flavour windows" runs it with the variables from
# Iglu's settings; docs/admin/windows-igloos.md walks through that. The API token
# comes from PROXMOX_USERNAME and PROXMOX_TOKEN in the environment.
packer {
  required_version = ">= 1.11.0"
  required_plugins {
    proxmox = {
      source  = "github.com/hashicorp/proxmox"
      version = "= 1.2.4"
    }
  }
}

variable "proxmox_url" {
  type        = string
  description = "The Proxmox API, with its path: https://pve1.firm.example:8006/api2/json."
}

variable "skip_tls_verify" {
  type    = bool
  default = false
}

variable "node" {
  type        = string
  description = "The node the build runs on."
}

variable "pool" {
  type        = string
  description = "The resource pool of the igloos, so that Iglu may clone the template."
}

variable "storage" {
  type        = string
  description = "The storage of the template's disks and its cloud-init drive."
}

variable "bridge" {
  type        = string
  description = "A bridge with the internet and DHCP, on which the VM and this machine reach each other."
}

variable "iso_storage" {
  type        = string
  description = "The storage that the drivers and the build's own CD are put on. It must hold ISO images."
}

variable "cpu_type" {
  type        = string
  default     = "x86-64-v2-AES"
  description = "The processor igloos see. Every node must offer it, or they cannot move while running."
}

variable "name" {
  type        = string
  description = "The template's name on Proxmox."
}

variable "description" {
  type        = string
  description = "The template's notes on Proxmox. scripts/scan-template.sh reads its id and version from them."
}

variable "windows" {
  type        = string
  description = "Which Windows it is: 11, 2025 or 2022."
  validation {
    condition     = contains(["11", "2025", "2022"], var.windows)
    error_message = "The build knows Windows 11, Server 2025 and Server 2022."
  }
}

variable "windows_iso" {
  type        = string
  description = "The installer image, as Proxmox names it: local:iso/windows-11-enterprise.iso."
}

variable "windows_image" {
  type        = string
  description = "The edition's name inside the installer image, such as Windows 11 Enterprise."
}

variable "windows_language" {
  type        = string
  description = "The language of the installer image, such as en-US or de-DE."
}

variable "password" {
  type        = string
  sensitive   = true
  description = "Of the Administrator during the build, made for this build alone. No igloo has a use for it."
}

variable "iglu_url" {
  type        = string
  description = "Iglu's internal listener, which the agent calls."
}

variable "build_id" {
  type = string
}

variable "languages" {
  type        = list(string)
  description = "The optional parts: python, r, oracle."
}

variable "programs" {
  type        = string
  description = "The name of a folder on the CD whose install.ps1 installs the firm's own programs, or nothing."
}

variable "cd_files" {
  type        = list(string)
  description = "What setup.ps1 needs beside it, and the firm's folder."
}

variable "enrol_key_file" {
  type = string
}

variable "out" {
  type        = string
  description = "The folder that gets the program manifest, the SBOM and the vulnerability scan."
}

locals {
  # Red Hat's drivers for Proxmox's devices, signed by Microsoft. To move to a
  # newer release, change both together.
  virtio     = "0.1.302"
  iso_sha256 = "303f7ae40dad495d6ae474fdc571df58958a4dbc5c37a522d80f9a203867949d"

  answers = {
    password = var.password
    image    = var.windows_image
    language = var.windows_language
    drivers  = { "11" = "w11", "2025" = "2k25", "2022" = "2k22" }[var.windows]
  }
  # The CD has this label, which bootstrap.ps1 and the steps below look for.
  cd = "$((Get-Volume -FileSystemLabel IGLU).DriveLetter):"
}

source "proxmox-iso" "windows" {
  proxmox_url              = var.proxmox_url
  insecure_skip_tls_verify = var.skip_tls_verify
  task_timeout             = "30m"

  node                 = var.node
  pool                 = var.pool
  vm_name              = var.name
  template_description = var.description
  tags                 = "iglu-template"

  # What Windows 11 asks for: UEFI, Secure Boot and a TPM.
  # https://pve.proxmox.com/wiki/Windows_11_guest_best_practices
  os              = "win11"
  machine         = "q35"
  bios            = "ovmf"
  cpu_type        = var.cpu_type
  cores           = 4
  memory          = 8192
  qemu_agent      = true
  scsi_controller = "virtio-scsi-single"
  efi_config {
    efi_storage_pool  = var.storage
    efi_type          = "4m"
    pre_enrolled_keys = true
  }
  tpm_config {
    tpm_storage_pool = var.storage
    tpm_version      = "v2.0"
  }

  # scsi0, the network card and cloud-init: what Iglu sets up in each igloo.
  disks {
    type         = "scsi"
    storage_pool = var.storage
    disk_size    = "64G"
    discard      = true
    io_thread    = true
  }
  network_adapters {
    model  = "virtio"
    bridge = var.bridge
  }
  cloud_init              = true
  cloud_init_storage_pool = var.storage

  boot_iso {
    type     = "sata"
    iso_file = var.windows_iso
    unmount  = true
  }
  additional_iso_files {
    type             = "sata"
    iso_url          = "https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-${local.virtio}-1/virtio-win-${local.virtio}.iso"
    iso_checksum     = "sha256:${local.iso_sha256}"
    iso_storage_pool = var.iso_storage
    unmount          = true
  }
  additional_iso_files {
    type     = "sata"
    cd_label = "IGLU"
    cd_files = var.cd_files
    cd_content = {
      "Autounattend.xml" = templatefile("${abspath(path.root)}/autounattend.xml", local.answers)
      "unattend.xml"     = templatefile("${abspath(path.root)}/unattend.xml", local.answers)
      "build.json" = jsonencode({
        iglu_url  = var.iglu_url
        build_id  = var.build_id
        languages = var.languages
        programs  = var.programs
      })
    }
    iso_storage_pool = var.iso_storage
    unmount          = true
  }

  # The installer image waits for a key before it starts, and its disk, which
  # comes first, has nothing to start until Windows is on it. A space bar that comes
  # too early opens the boot menu, which waits for ever. Enter picks the installer there.
  boot         = "order=scsi0;sata0"
  boot_wait    = "2s"
  boot_command = [for i in range(15) : "<enter><wait2>"]

  # bootstrap.ps1 opens this way in, and seal.ps1 closes it. The certificate is
  # the VM's own, so the build needs a network that is trusted.
  communicator   = "winrm"
  winrm_username = "Administrator"
  winrm_password = var.password
  winrm_use_ssl  = true
  winrm_insecure = true
  winrm_use_ntlm = true
  winrm_timeout  = "3h"
}

build {
  sources = ["source.proxmox-iso.windows"]

  # As LocalSystem, by the number that it has in every language, because Windows Update refuses to work for a remote session.
  provisioner "powershell" {
    elevated_user     = "S-1-5-18"
    elevated_password = ""
    inline            = ["& \"${local.cd}\\setup.ps1\""]
  }
  provisioner "windows-restart" {
    restart_timeout = "30m"
  }
  # Twice: some updates are offered once others are in. Windows may restart once more by
  # itself some minutes after an update, and check_registry waits until it has.
  provisioner "powershell" {
    elevated_user     = "S-1-5-18"
    elevated_password = ""
    inline            = ["& \"${local.cd}\\updates.ps1\""]
  }
  provisioner "windows-restart" {
    restart_timeout = "60m"
    check_registry  = true
  }
  provisioner "powershell" {
    elevated_user     = "S-1-5-18"
    elevated_password = ""
    inline            = ["& \"${local.cd}\\updates.ps1\""]
  }
  provisioner "windows-restart" {
    restart_timeout = "60m"
    check_registry  = true
  }
  provisioner "powershell" {
    inline = ["& \"${local.cd}\\scan.ps1\""]
  }
  provisioner "file" {
    direction   = "download"
    sources     = ["C:/iglu-build/manifest.json", "C:/iglu-build/sbom.cdx.json", "C:/iglu-build/scan.json"]
    destination = "${var.out}/"
  }
  # Not on the CD, which lies on the ISO storage while the build runs.
  provisioner "file" {
    source      = var.enrol_key_file
    destination = "C:/iglu-build/enrol.key"
  }
  provisioner "powershell" {
    inline = ["& \"${local.cd}\\seal.ps1\""]
  }

  post-processor "manifest" {
    output = "${var.out}/packer.json"
  }
}
