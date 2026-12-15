stack "test" {
  components {
    terraform {
      component "network" {
        metadata {
          component = "vpc"
        }
        vars {
          cidr = "10.60.0.0/16"
        }
      }
    }
  }
}
