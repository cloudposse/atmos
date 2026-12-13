package atmos

errors[msg] {
  input.vars.zone_name == ""
  msg := "zone_name must be set"
}
