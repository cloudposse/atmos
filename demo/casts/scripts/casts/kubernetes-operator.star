load("../../casts.star", "demo_config", "demo_policy", "finish")

def approve_and_merge(c):
    c.run("""jq -Rs '{body: .}' "$GITHUB_STEP_SUMMARY" | curl -fsS --netrc-file "$AUTHOR_NETRC" -H 'Content-Type: application/json' --data-binary @- "$COMMENTS_API" >/dev/null""")
    c.run("""curl -fsS --netrc-file "$REVIEWER_NETRC" -H 'Content-Type: application/json' -d '{"event":"APPROVED","body":"Reviewed the Terraform plan"}' "$PR_API/reviews" | jq -e '.state | ascii_upcase == "APPROVED"'""")
    c.run("""curl -fsS --netrc-file "$AUTHOR_NETRC" -H 'Content-Type: application/json' -d '{"Do":"merge"}' "$PR_API/merge" """)

def verify_delivery(c):
    c.run("""plan=$(awk '/^    Plan: plan-/ {print $2; exit}' "$GITHUB_STEP_SUMMARY")
revision=$(curl -fsS "$PR_API" | jq -er .merge_commit_sha)
kubectl -n operator-demo get atmoscomponent message -o json |
    jq -e --arg plan "$plan" --arg revision "$revision" '.status.plan == $plan and .status.lastAppliedRevision == $revision'""")

def operator_cast_policy(text):
    demo_policy(text)
    if "\n" in text.replace("\r\n", ""):
        fail("operator cast contains a line feed without a carriage return")

def main():
    config = demo_config("examples/kubernetes-operator/reviewed-apply", fixture="kubernetes-operator")
    config["shell"] = "/bin/sh"
    config["working_directory"] = "../../examples/kubernetes-operator"
    config["defaults"]["cast"]["height"] = 20
    # These steps capture pipes. Terminal players need CRLF to return to column one.
    config["replacements"].update({"\r\n": "\r\n", "\n": "\r\n"})
    config["policy"] = operator_cast_policy
    rec = cast.recorder(title="Apply a reviewed Terraform plan with the Atmos operator", **config)
    rec.comment("Preview the pull request in K3s and upload its Terraform plan to S3")
    rec.run('atmos plugin run operator -- plan --instance operator-bar --service-account demo-runner source "$PR_HEAD_SHA" demo message',
            expect=cast.regex(r"plan-[0-9a-f]{64}"), timeout="2m", duration="2s")
    rec.run("""sed -n '/# terraform_data.demo will be created/,/Plan: 1 to add/p' "$GITHUB_STEP_SUMMARY" """,
            expect=["Hello from the reviewed stack", "1 to add, 0 to change, 0 to destroy"])
    rec.run('aws s3 ls s3://operator-reviewed-plans/demo/message/', expect=[".tfplan.tar", ".metadata.json"])
    rec.hidden(approve_and_merge)
    rec.comment("The reviewer approved the plan on the PR and the author merged it")
    rec.run("""curl -fsS "$PR_API/reviews" | jq -r '.[] | [.user.login, (.state | ascii_upcase)] | @tsv'""", expect=["reviewer", "APPROVED"])
    rec.run("""curl -fsS "$PR_API" | jq '{merged, merge_commit_sha}'""", expect='"merged": true')
    rec.comment("Reconcile the merged branch and wait for the reviewed apply")
    rec.run("atmos kubernetes apply delivery -s demo", expect="AtmosComponent")
    rec.run("kubectl -n operator-demo wait atmoscomponent/message --for=condition=Ready --timeout=2m", expect="condition met", timeout="3m", duration="2s")
    rec.run("atmos plugin run operator -- get message --instance operator-bar", expect=["Applied", "plan-"])
    rec.run("""kubectl -n operator-demo get secret demo-outputs -o json | jq -r '.data.message | @base64d | fromjson'""",
            expect="Hello from the reviewed stack")
    rec.hidden(verify_delivery)
    rec.comment("Watch the controller reconcile the same commit under its reviewed approval policy")
    rec.run("atmos plugin run operator -- logs --instance operator-bar --tail 2", expect="/controller]")
    rec.run("atmos plugin run operator -- reconcile message --instance operator-bar")
    rec.terminal.send("atmos plugin run operator -- logs --instance operator-bar --tail 6 -f")
    rec.terminal.wait("PlanMismatch", timeout="2m")
    rec.terminal.key("ctrl+c")
    rec.terminal.wait("> ", timeout="30s")
    rec.terminal.send("exit 0")
    rec.terminal.close()
    rec.hidden(lambda c: c.run("kubectl -n operator-demo wait atmoscomponent/message --for=jsonpath='{.status.runReason}'=PlanMismatch --timeout=1m"))
    rec.comment("The converged plan differs from the approved creation plan. Reviewed mode holds.")
    rec.run("atmos plugin run operator -- get message --instance operator-bar", expect=["PlanMismatch", "plan-"])
    rec.pause("2s")
    finish(rec)

main()
