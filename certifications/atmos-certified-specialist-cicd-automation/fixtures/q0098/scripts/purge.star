#!/usr/bin/env atmos
def main(args, flags):
    print("purging {} force={}".format(args["bucket"], flags["force"]))

cli.command(
    description = "Purge a bucket",
    args = [cli.arg("bucket", description = "Bucket to purge")],
    flags = [cli.flag("force", type = "bool", required = True, description = "Skip the safety check")],
    run = main,
)
