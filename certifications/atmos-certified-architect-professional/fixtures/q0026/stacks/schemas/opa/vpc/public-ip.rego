package atmos

errors["Public IPs on launch are not allowed in prod"] {
    input.vars.stage == "prod"
    input.vars.map_public_ip_on_launch == true
}
