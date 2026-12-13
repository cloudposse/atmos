stack "prod" {
  vars { stage = "prod" }
  components {
    terraform {
      vpc {
        vars { cidr_block = "10.2.0.0/16" }
      }
    }
  }
}
