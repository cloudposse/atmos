load("../cast_checks.star", "load_text", "strip_ansi", "assert_no_experimental", "assert_colored", "assert_no_error_output", "assert_no_local_paths")

def validate():
    text = load_text("../../website/static/casts/examples/atlantis/repo-config.cast")
    assert_no_experimental(text)
    assert_no_error_output(text)
    assert_no_local_paths(text)
    lines = strip_ansi(text).splitlines()
    generate = "> atmos atlantis generate repo-config"
    full = "✓ Generated atlantis.yaml with 2 projects."
    selected = "✓ Generated atlantis.yaml with 1 project."
    show = "> grep -E 'name:|run:' atlantis.yaml"
    show_selected = "> grep 'name:' atlantis.yaml"
    steps = [generate, full, show, generate + " --label=atlantis:true", selected, show_selected]
    for step in steps:
        if len([line for line in lines if line == step]) != 1:
            fail("expected exactly one {!r} in the Atlantis cast".format(step))
    positions = [lines.index(step) for step in steps]
    if positions != sorted(positions):
        fail("each generation must report its project count before grep")
    assert_colored(text, full)
    assert_colored(text, selected)

    config = "\n".join(lines[positions[2] + 1:positions[3]])
    for stack in ["demo", "qa"]:
        for needle in [
            "name: " + stack + "-hello",
            'atmos terraform plan hello -s {} -input=false -out="$PLANFILE"'.format(stack),
            'atmos terraform apply hello -s {} --planfile "$PLANFILE"'.format(stack),
        ]:
            if needle not in config:
                fail("atlantis cast missing {!r}".format(needle))
    names = [line.strip() for line in lines[positions[-1] + 1:] if "name:" in line]
    if names != ["- name: demo-hello"]:
        fail("atlantis cast must show only demo-hello after label selection")

validate()

def validate_lab():
    text = strip_ansi(load_text("../../website/static/casts/examples/atlantis/repo-config.cast"))
    lines = text.splitlines()
    heads = [line.split()[-1] for line in lines if line.startswith("Gitea PR #1:")]
    hashes = [line.split()[-1] for line in lines if line.startswith("Saved plan SHA256:")]
    if len(heads) != 1 or not regex.search(r"^[0-9a-f]{40}$", heads[0]):
        fail("Expected one Gitea PR head")
    if len(hashes) != 1 or not regex.search(r"^[0-9a-f]{64}$", hashes[0]):
        fail("Expected one saved plan digest")
    ordered = [
        "> atmos lab up",
        "Running locally: atlantis, gitea",
        "> atmos lab validate",
        "Gitea PR #1: Change demo greeting @ " + heads[0],
        "stacks/deploy/demo.yaml: Hello from Atlantis -> Reviewed locally",
        "Ran Plan for project: `demo-hello` dir: `.` workspace: `default`",
        '+ message = "Reviewed locally (demo)"',
        "Saved plan SHA256: " + hashes[0],
        "> atmos lab approve --revision=" + heads[0],
        "Review #1 by reviewer: APPROVED " + heads[0],
        "PR comment: atlantis apply -p demo-hello",
        "Ran Apply for project: `demo-hello` dir: `.` workspace: `default`",
        "Applied plan SHA256: " + hashes[0],
        "demo-hello.tfstate: Reviewed locally (demo)",
        "qa-hello: no plan, no apply, no state",
        "> atmos lab down",
        "Remaining lab resources: 0 containers, 0 networks, 0 volumes",
    ]
    last = lines.index("> grep 'name:' atlantis.yaml")
    for line in ordered:
        if line not in lines or lines.index(line) <= last:
            fail("Missing or out-of-order lab evidence: " + line)
        last = lines.index(line)
    if regex.search(r"(?i)authorization:|bearer |token |secret|https?://[^/ ]+@|Ran (Plan|Apply) for project: `qa-hello`", text):
        fail("Unexpected credentials or QA activity")

validate_lab()
