variable "cidr" {
  type = string
}

component "network" {
  source    = "./modules/network"
  providers = {}
  inputs    = { cidr = var.cidr }
}

component "app" {
  source    = "./modules/app"
  providers = {}
  inputs    = { network_cidr = component.network.cidr }
}
