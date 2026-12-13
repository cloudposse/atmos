package atmos

errors[message] {
  count(input.cli_args) >= 2
  input.cli_args[0] == "terraform"
  input.cli_args[1] == "apply"
  input.vars.waf_enabled == false
  message := "the CDN cannot be applied without the WAF"
}
