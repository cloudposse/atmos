terraform {
  backend "kubernetes" {
    secret_suffix     = "operator-demo"
    namespace         = "default"
    in_cluster_config = true
  }
}

variable "message" { type = string }
variable "stage" { type = string }

resource "terraform_data" "demo" {
  input = var.message
}

output "message" { value = terraform_data.demo.output }
