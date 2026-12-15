variable "cidr" {
  type = string
}

data "aws_vpc" "selected" {
  cidr_block = var.cidr
}

data "aws_subnets" "workers" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.selected.id]
  }
  tags = { Tier = "private" }
}

output "subnet_ids" {
  value = sort(data.aws_subnets.workers.ids)
}
