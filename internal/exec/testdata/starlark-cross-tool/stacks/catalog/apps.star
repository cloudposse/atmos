def web_app(name, cidr, ami_id, replicas=2, image_version="2026.12.1"):
    app = stack.new(name=name)
    component.new("worker-image", stack=app, kind="packer", vars={
        "image_version": image_version,
    })
    network = component.new("network", stack=app, component="vpc", vars={"cidr": cidr})
    cluster = component.new("cluster", stack=app, component="eks", vars={
        "cluster_name": name,
        "subnet_ids": network.output("subnet_ids"),
        "worker_ami_id": ami_id,
    })
    component.new("web", stack=app, kind="helmfile", vars={
        "cluster_name": cluster.output("cluster_name"),
        "replicas": replicas,
    })
    return app
