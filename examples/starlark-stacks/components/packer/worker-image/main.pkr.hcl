packer {
  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = ">= 1.3.0"
    }
  }
}

variable "image_version" {
  type = string
}

variable "eks_base_ami" {
  type = string
}

source "amazon-ebs" "worker" {
  ami_name      = "storefront-eks-${var.image_version}"
  source_ami    = var.eks_base_ami
  instance_type = "m6i.large"
  ssh_username  = "ec2-user"
  tags          = { ImageVersion = var.image_version }
}

build {
  sources = ["source.amazon-ebs.worker"]

  post-processor "manifest" {
    output = "manifest.json"
  }
}
