package atmos

errors[msg] {
  input.vars.stage == "dev"
  msg := "dev stacks are blocked"
}
