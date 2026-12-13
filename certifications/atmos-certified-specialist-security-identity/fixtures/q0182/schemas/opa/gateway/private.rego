package atmos

deny[msg] {
  input.vars.public_endpoint == true
  msg := "gateway endpoints must stay private in prod"
}
