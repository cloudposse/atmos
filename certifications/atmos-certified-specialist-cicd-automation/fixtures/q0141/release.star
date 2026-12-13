#!/usr/bin/env atmos
def main(args, flags):
    print("{} {} {}".format(args["service"], flags["region"], flags["api_key"]))

cli.command(
    description = "Release a service",
    args = [cli.arg("service", description="Service to release")],
    flags = [
        cli.flag("region", choices=["us-east-1", "eu-west-1"], default="us-east-1", env="RELEASE_REGION", description="Target region"),
        cli.flag("api_key", required=True, env="RELEASE_API_KEY", description="Release API key"),
    ],
    run = main,
)
