#!/usr/bin/env atmos
def main(args, flags):
    print("{} {} {}".format(args["service"], flags["replicas"], flags["dry-run"]))

cli.command(
    description = "Scale a service",
    args = [cli.arg("service", description = "Service to scale")],
    flags = [
        cli.flag("replicas", type = "int", shorthand = "r", default = 2, description = "Replica count"),
        cli.flag("dry-run", type = "bool", description = "Print the plan only"),
    ],
    run = main,
)
