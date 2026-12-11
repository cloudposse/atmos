load("../../casts.star", "demo_config", "demo_policy", "finish")

def post_ci_plan(c):
    c.run("""set -eu
atmos operator plan --format human --summary-file "$CI_PLAN" source "$PR_HEAD_SHA" demo message > "$CI_PLAN.txt"
awk '/^    Plan: plan-/ {print $2; exit}' "$CI_PLAN" > "$CI_RECEIPT"
grep -Eq '^plan-[0-9a-f]{64}$' "$CI_RECEIPT"
sed 's/^/    /' "$CI_PLAN.txt" > "$CI_PLAN.comment"
tree=$(git rev-parse 'HEAD^{tree}')
for suffix in .tfplan.tar .tfplan.tar.metadata.json; do
  aws s3api head-object --bucket operator-reviewed-plans --key "demo/message/$tree$suffix" | jq -e '.ContentLength > 0' >/dev/null || exit 1
done
test -s "$CI_PLAN" && grep -q 'Hello from the reviewed stack' "$CI_PLAN"
jq -Rs '{body: .}' "$CI_PLAN.comment" | curl --max-time 10 -fsS --netrc-file "$AUTHOR_NETRC" -H 'Content-Type: application/json' --data-binary @- "$COMMENTS_API" | jq -e '.body | contains("terraform_data.demo")'""")

def approve_and_merge(c):
    c.run("""curl --max-time 10 -fsS --netrc-file "$REVIEWER_NETRC" -H 'Content-Type: application/json' -d '{"event":"APPROVED","body":"Reviewed the Terraform plan"}' "$PR_API/reviews" | jq -e '.state | ascii_upcase == "APPROVED"'""")
    c.run("""curl --max-time 10 -fsS --netrc-file "$AUTHOR_NETRC" -H 'Content-Type: application/json' -d '{"Do":"merge"}' "$PR_API/merge" """)

def verify_delivery(c):
    c.run("""set -eu
revision=$(curl --max-time 10 -fsS "$PR_API" | jq -er '.merge_commit_sha | select(length == 40)')
kubectl -n operator-demo wait atmoscomponent/message --for=jsonpath='{.status.lastAppliedRevision}'="$revision" --timeout=2m &&
kubectl -n operator-demo get atmoscomponent message -o json |
    jq -e --arg plan "$(cat "$CI_RECEIPT")" --arg revision "$revision" '.status.plan == $plan and .status.lastAppliedRevision == $revision and .status.runReason == "Applied"' &&
kubectl -n operator-demo get secret demo-outputs -o json | jq -e '.data.message | @base64d | fromjson == "Hello from the reviewed stack"'""")

def operator_cast_policy(text):
    demo_policy(text)
    if "\n" in text.replace("\r\n", ""):
        fail("operator cast contains a line feed without a carriage return")

def main():
    config = demo_config("examples/kubernetes-operator/reviewed-apply", fixture="kubernetes-operator")
    config["shell"] = "/bin/sh"
    config["working_directory"] = "../../examples/kubernetes-operator"
    config["defaults"]["cast"]["height"] = 24
    config["replacements"].update({"\r\n": "\r\n", "\n": "\r\n"})
    config["policy"] = operator_cast_policy
    rec = cast.recorder(title="Review a stack change and see the operator apply it", **config)
    rec.hidden(post_ci_plan)
    rec.run("""curl --max-time 10 -fsS "$PR_API" | jq -er '"PR #\\(.number)  \\(.title)  (\\(.head.ref) into \\(.base.ref))"'""",
            display="# Pull request", expect="Change the Terraform message")
    rec.comment("The PR has a plan for review. To preview the same pushed checkout locally:")
    rec.run("atmos operator plan source HEAD demo message", expect=["Plan for message in stack demo", "terraform_data.demo", "Hello from the reviewed stack", "1 to add, 0 to change, 0 to destroy"], timeout="2m", duration="2s")
    rec.hidden(approve_and_merge)
    rec.run("""curl --max-time 10 -fsS "$PR_API/reviews" | jq -er '.[] | select((.state|ascii_upcase)=="APPROVED") | "\\(.user.login) approved the change"'
curl --max-time 10 -fsS "$PR_API" | jq -er 'select(.merged) | "PR #\\(.number) merged into \\(.base.ref)"'""",
            display="# Pull request activity", expect=["reviewer approved the change", "merged into main"])
    rec.hidden(verify_delivery)
    rec.comment("The operator checked the reviewed plan and deployed the merged change.")
    rec.run("atmos operator get message --status", expect=["message", "Applied"])
    rec.comment("Optional: request another run at the same revision and follow the controller.")
    rec.run("atmos operator reconcile message")
    rec.terminal.send("atmos operator logs --events --tail 2 -f")
    rec.terminal.wait("PlanMismatch", timeout="2m")
    rec.terminal.key("ctrl+c")
    rec.terminal.wait("> ", timeout="30s")
    rec.terminal.send("exit 0")
    rec.terminal.close()
    rec.comment("The resource now exists. The creation plan cannot authorize a different plan.")
    rec.run("atmos operator get message --status", expect=["message", "PlanMismatch"])
    rec.pause("2s")
    finish(rec)

main()
