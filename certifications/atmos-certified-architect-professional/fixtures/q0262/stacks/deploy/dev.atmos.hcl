stack "dev" {
  vars { stage = "dev" }
  components {
    terraform {
      api {
        vars {
          team    = upper("core")
          labels  = atmos::append(["private"])
          raw     = atmos::literal("{{ keep }}")
          service = "svc-${atmos::literal("api")}"
        }
      }
    }
  }
}
