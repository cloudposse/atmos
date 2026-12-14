components {
  terraform {
    component "app" {
      vars {
        owner    = atmos::env("ATMOS_TEST_FORMAT_OWNER")
        replicas = 1
        zones    = ["a", "b"]
        tags     = { team = "platform", stage = "default" }
        cidr     = atmos::terraform::state("missing", "production", ".cidr")
      }
      dependencies {
        components = [{ name = "network" }]
      }
    }
  }
}
