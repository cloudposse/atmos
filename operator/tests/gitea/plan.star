# This script runs inside the Gitea Actions job. The operator stores the receipt.
revision = os.getenv("REVISION")
summary = fs.mkdtemp(prefix="atmos-preview-") + "/plan.md"
defer(fs.remove, summary.rsplit("/", 1)[0], recursive=True)
atmos.run(["plugin", "run", "operator", "--", "--kubeconfig", "/planner/kubeconfig", "branch-plan", "--summary-file", summary, "-n", "default", "--service-account", "demo-runner", "demo", revision, "local", "example"],
          working_directory="/tools")
steps.http(
    url=os.getenv("COMMENT_URL") + "/" + os.getenv("PR_NUMBER") + "/comments",
    method="POST",
    headers={"Content-Type": "application/json", "Authorization": "token " + os.getenv("PLAN_COMMENT_TOKEN")},
    body=json.encode({"body": fs.read_file(summary)}),
    expect={"status": [201]},
    output="none",
)
