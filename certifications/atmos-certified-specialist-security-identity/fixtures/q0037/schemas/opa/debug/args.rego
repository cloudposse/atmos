package atmos

errors[message] {
  message := sprintf("cli_args=%v", [object.get(input, "cli_args", "ABSENT")])
}
