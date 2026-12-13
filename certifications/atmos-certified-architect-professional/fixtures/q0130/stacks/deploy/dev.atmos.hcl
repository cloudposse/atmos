stack "dev" {
  import = ["catalog/network.atmos.hcl", "catalog/search.yaml"]
  vars { stage = "dev" }
}
