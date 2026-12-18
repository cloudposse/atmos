stack "production" {
  vars {
    owner = "team"
  }
  components {
    terraform {
      component "network" {}
      component "app" {
        vars {
          replicas = 3
          id = atmos::terraform::state("network", "production", ".id")
        }
        dependencies {
          components = [{ name = "network" }]
        }
      }
    }
  }
}
