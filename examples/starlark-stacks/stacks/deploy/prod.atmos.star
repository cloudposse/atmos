catalog = module.load("../catalog/service.star")

prod = stack.new(name="prod")
network = component.new("network", stack=prod, component="vpc", vars={"cidr": "10.40.0.0/16"})
catalog.service(prod, "api", network, replicas=4)
catalog.service(prod, "worker", network)
