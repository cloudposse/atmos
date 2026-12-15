def service(stack, name, network, replicas=2):
    return component.new(name, stack=stack, component="service", vars={
        "replicas": replicas,
        "vpc_id": network.output("vpc_id"),
    })
