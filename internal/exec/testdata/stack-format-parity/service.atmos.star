def service(stack, network, replicas=2):
    return component.new("app", stack=stack, vars={
        "replicas": replicas,
        "id": network.output("id"),
    })

prod = stack.new("production", vars={"owner": "team"})
network = component.new("network", stack=prod)
service(prod, network, replicas=3)
