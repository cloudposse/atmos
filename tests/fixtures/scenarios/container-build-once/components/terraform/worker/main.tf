variable "stage" {
  type = string
}

variable "image" {
  type = string
}

resource "terraform_data" "deployment" {
  input = {
    stage = var.stage
    image = var.image
  }
}

output "image" {
  value = terraform_data.deployment.output.image
}
