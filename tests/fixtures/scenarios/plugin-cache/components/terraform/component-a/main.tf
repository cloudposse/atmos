terraform {
  required_providers {
    null = {
      source  = "registry.opentofu.org/hashicorp/null"
      version = "3.3.0"
    }
  }
}

resource "null_resource" "example" {
  triggers = {
    value = var.value
  }
}

variable "value" {
  type    = string
  default = "component-a"
}

output "value" {
  value = var.value
}
