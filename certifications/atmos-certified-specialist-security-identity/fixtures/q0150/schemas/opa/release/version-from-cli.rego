package atmos

errors["app_version must be passed with -var on the command line"] {
  not input.tf_cli_vars.app_version
}
