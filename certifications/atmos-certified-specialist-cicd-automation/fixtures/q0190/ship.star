#!/usr/bin/env atmos
def main(args, flags):
    print("shipping {} with {} workers".format(args["service"], flags["workers"]))

cli.command(
    description = "Ship a service",
    args = [cli.arg("service", description="Service to ship")],
    flags = [cli.flag("workers", type="int", shorthand="w", default=4)],
    run = main,
)
