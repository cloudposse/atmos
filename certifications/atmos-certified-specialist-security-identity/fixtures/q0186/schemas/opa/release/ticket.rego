package atmos

errors["prod changes need a CHANGE_TICKET environment variable"] {
  not input.process_env.CHANGE_TICKET
}
