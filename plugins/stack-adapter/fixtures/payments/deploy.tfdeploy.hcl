deployment "prod" {
  inputs = { cidr = "10.20.0.0/16" }
}

deployment "dev" {
  inputs = { cidr = "10.10.0.0/16" }
}
