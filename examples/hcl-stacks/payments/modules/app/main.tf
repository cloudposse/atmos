variable "network_cidr" {
  type = string
}

resource "terraform_data" "app" {
  input = var.network_cidr
}

output "received" {
  value = terraform_data.app.output
}
