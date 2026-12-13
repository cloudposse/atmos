package atmos

errors[message] {
    some key
    input.vars[key]
    contains(lower(key), "token")
    message := sprintf("vars.%s looks like a credential; move it to env", [key])
}
