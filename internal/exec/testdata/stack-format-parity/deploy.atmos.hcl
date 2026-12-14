stack "production" {
  import = ["catalog/base"]
  components {
    terraform {
      component "network" {}
      component "app" {
        vars {
          replicas = 3
          zones    = ["c"]
          tags     = { stage = "prod" }
          cidr     = "10.40.0.0/16"
        }
      }
    }
  }
}
