# Run inside Atlantis. Only a verdict or the validated state lineage leaves the container.

def read(path, expected, method = "HEAD"):
    return steps.http(
        url = "http://aws:4566/" + path,
        method = method,
        s3_read = "FLOCI",
        follow_redirects = False,
        expect = {"status": [expected]},
        timeout = "10s",
        output = "none",
    )

def check(phase):
    # The backend appears during init. Only apply may create the resource bucket.
    if phase not in ["empty", "planned", "applied"]:
        fail("Expected a demo phase")

    read("atlantis-demo-state/", 404 if phase == "empty" else 200)
    read("atlantis-demo-hello/", 200 if phase == "applied" else 404)
    read("atlantis-qa-state/", 404)
    read("atlantis-qa-hello/", 404)

    if phase != "applied":
        return "verified"

    # Inspect the object independently of Terraform. Keep raw state inside this script.
    state = json.decode(read("atlantis-demo-state/demo/hello.tfstate", 200, "GET").value)
    resources = state["resources"]
    if len(resources) != 1:
        fail("Expected exactly one managed bucket")

    bucket = resources[0]
    if (bucket["mode"] != "managed" or bucket["type"] != "aws_s3_bucket" or
        len(bucket["instances"]) != 1 or
        bucket["instances"][0]["attributes"]["id"] != "atlantis-demo-hello"):
        fail("Remote state does not match the reviewed bucket")

    if state["outputs"]["message"]["value"] != "Reviewed locally (demo)":
        fail("Unexpected demo output")

    if not regex.search(
        "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
        state["lineage"],
    ):
        fail("Invalid state lineage")

    return state["lineage"]

output = check(ctx.args[0])
