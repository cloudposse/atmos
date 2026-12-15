variable "cidr" {
  type = string
}

output "vpc_id" {
  value = "vpc-${substr(sha256(var.cidr), 0, 8)}"
}
