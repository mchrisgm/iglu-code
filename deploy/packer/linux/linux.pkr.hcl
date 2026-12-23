# Builds the template of igloos that are Linux virtual machines (spec §12.7,
# §12.18), with HashiCorp's Proxmox plugin: Debian from its installer image,
# then the same provisioning as the container templates.
#
# "iglu-admin template build" runs it for the flavours linux-vm and gpu-vm, which
# adds NVIDIA's driver (spec §12.17), with the variables from Iglu's settings;
# docs/admin/templates.md walks through that. The API token comes from
# PROXMOX_USERNAME and PROXMOX_TOKEN in the environment.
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
  description = "The storage of the template's disk and its cloud-init drive."
}

variable "bridge" {
  type        = string
  description = "A bridge with the internet and DHCP, on which the VM and this machine reach each other."
}

variable "iso_storage" {
  type        = string
  description = "The storage the installer image is put on. It must hold ISO images."
}

variable "iso_mirror" {
  type        = string
  description = "Where Debian's archive of installer images is, without a slash at the end."
}

variable "cpu_type" {
  type        = string
  default     = "x86-64-v2-AES"
  description = "The processor igloos see. Every node must offer it, or they cannot move while running."
}

variable "uefi" {
  type        = bool
  default     = false
  description = "Whether the machine starts by UEFI, which Proxmox advises for one that gets a graphics card."
}

variable "name" {
  type        = string
  description = "The template's name on Proxmox."
}

variable "description" {
  type        = string
  description = "The template's notes on Proxmox. scripts/scan-template.sh reads its id and version from them."
}

variable "files" {
  type        = string
  description = "A folder with what deploy/template/provision.sh needs."
}

variable "out" {
  type        = string
  description = "The folder that gets the package manifest, the SBOM and the vulnerability scan."
}

variable "ssh_public_key" {
  type        = string
  description = "A key made for this build alone; the template does not keep it."
}

variable "ssh_private_key_file" {
  type = string
}

locals {
  # Debian 12. To move to a newer release, change both together; the sums are in
  # SHA256SUMS beside the image.
  debian     = "12.15.0"
  iso_sha256 = "cd4462c06aa8892e692c0c4b9c17802f38c8ab8690e85cbfb5ccaa5956e9af17"

  preseed = templatefile("${abspath(path.root)}/preseed.cfg", { ssh_public_key = var.ssh_public_key, uefi = var.uefi })
}

source "proxmox-iso" "linux" {
  proxmox_url              = var.proxmox_url
  insecure_skip_tls_verify = var.skip_tls_verify
  task_timeout             = "15m"

  node                 = var.node
  pool                 = var.pool
  vm_name              = var.name
  template_description = var.description
  tags                 = "iglu-template"

  os              = "l26"
  machine         = "q35"
  bios            = var.uefi ? "ovmf" : "seabios"
  cpu_type        = var.cpu_type
  cores           = 4
  memory          = 4096
  qemu_agent      = true
  scsi_controller = "virtio-scsi-single"

  # scsi0, eth0 and cloud-init: what Iglu sets up in each igloo.
  disks {
    type         = "scsi"
    storage_pool = var.storage
    disk_size    = "20G"
    discard      = true
    io_thread    = true
  }
  # Without the keys of Secure Boot: NVIDIA's modules are built in the machine,
  # and nobody has signed them.
  dynamic "efi_config" {
    for_each = var.uefi ? [1] : []
    content {
      efi_storage_pool  = var.storage
      efi_type          = "4m"
      pre_enrolled_keys = false
    }
  }
  network_adapters {
    model  = "virtio"
    bridge = var.bridge
  }
  cloud_init                          = true
  cloud_init_storage_pool             = var.storage
  cloud_init_disable_upgrade_packages = true

  boot_iso {
    type             = "ide"
    iso_url          = "${var.iso_mirror}/${local.debian}/amd64/iso-cd/debian-${local.debian}-amd64-netinst.iso"
    iso_checksum     = "sha256:${local.iso_sha256}"
    iso_storage_pool = var.iso_storage
    unmount          = true
  }

  # The answers go over plain HTTP, so the installer checks their digest, which
  # it is given on its command line. What follows "---" stays on the installed
  # system's: its network card is eth0, by which the agent knows the igloo.
  http_content = { "/preseed.cfg" = local.preseed }
  boot_wait    = "10s"
  boot_command = [ # UEFI starts the image's GRUB, a BIOS its ISOLINUX
    var.uefi ? "c<wait3>linux /install.amd/vmlinuz " : "<esc><wait3>/install.amd/vmlinuz initrd=/install.amd/initrd.gz ",
    "auto=true priority=critical ",
    "url=http://{{ .HTTPIP }}:{{ .HTTPPort }}/preseed.cfg preseed/url/checksum=${md5(local.preseed)} ",
    "--- quiet net.ifnames=0<enter>",
    var.uefi ? "<wait3>initrd /install.amd/initrd.gz<enter><wait10>boot<enter>" : "",
  ]

  ssh_username         = "root"
  ssh_private_key_file = var.ssh_private_key_file
  ssh_timeout          = "60m"
}

build {
  sources = ["source.proxmox-iso.linux"]

  provisioner "shell" {
    script = "${path.root}/setup.sh"
  }
  provisioner "shell" {
    inline = ["install -d -m 0700 /root/iglu-build"]
  }
  provisioner "file" {
    source      = "${var.files}/"
    destination = "/root/iglu-build"
  }
  provisioner "shell" {
    inline = ["sh /root/iglu-build/provision.sh"]
  }
  provisioner "shell" {
    script = "${path.root}/scan.sh"
  }
  provisioner "file" {
    direction   = "download"
    sources     = ["/root/iglu-build/manifest.json", "/root/iglu-build/sbom.cdx.json", "/root/iglu-build/scan.json"]
    destination = "${var.out}/"
  }
  provisioner "shell" {
    script = "${path.root}/seal.sh"
  }

  post-processor "manifest" {
    output = "${var.out}/packer.json"
  }
}
