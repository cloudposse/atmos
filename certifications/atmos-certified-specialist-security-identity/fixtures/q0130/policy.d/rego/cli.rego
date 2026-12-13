package atmos.cli

denials contains msg if {
  input.command == "list workflows"
  msg := "workflow listing is disabled"
}
