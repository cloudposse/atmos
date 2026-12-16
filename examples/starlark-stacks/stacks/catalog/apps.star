def web_app(name, replicas=2):
    app = stack.new(name=name)
    component.new("shop", stack=app, component="site", vars={"replicas": replicas})
    component.new("admin", stack=app, component="site", vars={"replicas": 1})
