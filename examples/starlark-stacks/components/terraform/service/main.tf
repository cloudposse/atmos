variable "vpc_id" {
  type = string
}

variable "replicas" {
  type = number
}

output "deployment" {
  value = { network = var.vpc_id, replicas = var.replicas }
}
