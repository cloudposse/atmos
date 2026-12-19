# Generate the walkthrough from the safe summaries of a reviewed demo.

# Collect safe summaries including UI output for up, validate, approve and down under
# .context/atlantis-native-recording. Preserve the reviewed SHA and plan digest.
# Save the actual startup command (up or up --dev) in up-command.
# Generation and offline validation never start services or repeat the apply.

checks = module.load("../../cast_checks.star")
casts = module.load("../../casts.star")

def replay(rec, action, expect, args = ""):
    # Play the actual command summary without approving a second time.
    rec.run(
        "cat ../../atlantis-native-recording/" + action,
        display = "atmos atlantis " + action + args,
        expect = expect,
        interval = "2s",
    )

def generate():
    # Record the generator and replay the reviewed run, then verify the saved cast.
    config = casts.demo_config("examples/atlantis/repo-config", fixture = "atlantis")
    fixture = config["working_directory"]

    # Give the generator a real Git root without picking up the recorder’s Git settings.
    exec.run(
        ["git", "init", "--quiet"],
        working_directory = fixture,
        env = {"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"},
    )

    config["defaults"]["simulate"]["rate"] = "19ms"
    config["defaults"]["cast"]["width"] = 132
    rec = cast.recorder(title = "Review an Atlantis plan with Gitea and Floci", **config)

    rec.comment("Generate both projects")
    rec.run(
        "atmos atlantis generate repo-config",
        expect = "Generated atlantis.yaml with 2 projects.",
    )
    rec.run("grep -E 'name:|run:' atlantis.yaml", expect = ["demo-hello", "qa-hello"])

    rec.run(
        "atmos atlantis generate repo-config --label=atlantis:true",
        expect = "Generated atlantis.yaml with 1 project.",
    )
    rec.run("grep 'name:' atlantis.yaml", expect = "demo-hello", reject = "qa-hello")

    # Filtering is a preview. The live server sees both deployments, and only demo changes.
    rec.comment("Start the local stack and review the demo pull request")
    recording = "../../.context/atlantis-native-recording/"

    # Use the head shown in the recorded plan so the approval command matches it.
    summary = checks.strip_ansi(fs.read_file(recording + "validate"))
    revision = review_revision(summary.splitlines())
    saved = plan_digest(summary.splitlines(), "Saved plan SHA256:")
    applied = checks.strip_ansi(fs.read_file(recording + "approve"))
    if plan_digest(applied.splitlines(), "Applied plan SHA256:") != saved:
        fail("The applied plan differs from the reviewed plan")

    startup = fs.read_file(recording + "up-command").strip()
    if startup not in ["up", "up --dev"]:
        fail("Expected the recorded Atlantis startup command")
    replay(rec, "up", ["emulator.gitea", "emulator.atlantis-aws (Floci)", "container.atlantis"], startup[2:])
    if fs.exists(recording + "resume"):
        rec.comment("The same demo was stopped and resumed before the final review.")
    replay(rec, "validate", [revision, "Saved plan SHA256:", saved, "Ran Plan for project: `demo-hello`"])

    rec.comment("Approve this revision and apply its saved plan")
    replay(
        rec,
        "approve",
        [revision, "Applied plan SHA256:", saved, "qa-hello: no plan, no apply"],
        " --revision=" + revision,
    )

    replay(rec, "down", "Demo stopped")
    rec.generate()
    validate()

def validate():
    # Check both generator runs and the saved-plan commands shown between them.
    text = checks.load_text("../../website/static/casts/examples/atlantis/repo-config.cast")
    checks.assert_no_experimental(text)
    checks.assert_no_error_output(text)
    checks.assert_no_local_paths(text)

    lines = checks.strip_ansi(text).splitlines()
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
    checks.assert_colored(text, full)
    checks.assert_colored(text, selected)

    # Check the unfiltered preview on its own so the second run cannot hide a missing project.
    config = "\n".join(lines[positions[2] + 1:positions[3]])
    for needle in ["name: demo-hello", "name: qa-hello", "run: atmos terraform plan", "run: atmos terraform apply"]:
        if config.count(needle) != 1:
            fail("Expected one occurrence of " + needle)
    names = [line.strip() for line in lines[positions[-1] + 1:] if "name:" in line]
    if names != ["- name: demo-hello"]:
        fail("atlantis cast must show only demo-hello after label selection")

    validate_stack(lines, text)

def review_revision(lines):
    # Markdown code blocks add padding. Require one full, unambiguous commit ID.
    revisions = [line.strip() for line in lines if line.strip().startswith("Revision:")]
    if len(revisions) != 1 or not regex.search(r"^Revision: [0-9a-f]{40}$", revisions[0]):
        fail("Expected one Gitea PR head")
    return revisions[0].split()[-1]

def plan_digest(lines, label):
    # Markdown can wrap the entire digest onto the immediately following line.
    if "\n".join(lines).count(label) != 1:
        fail("Expected exactly one " + label)
    for i, line in enumerate(lines):
        line = line.strip(" \t")
        if not line.startswith(label):
            continue
        if line == label and i + 1 < len(lines):
            value = lines[i + 1].strip(" \t")
        elif regex.search(r"^[ \t]+", line[len(label):]):
            value = line[len(label):].strip(" \t")
        else:
            break
        if regex.search(r"^[0-9a-f]{64}$", value):
            return value
        break
    fail("Expected a full plan digest for " + label)

def next_label(lines, label):
    return [line for line in lines if line.startswith(label)][0]

def validate_stack(lines, text):
    # Follow the same reviewed revision through plan, apply and cleanup.
    text = checks.strip_ansi(text)
    saved = plan_digest(lines, "Saved plan SHA256:")
    if plan_digest(lines, "Applied plan SHA256:") != saved:
        fail("The applied plan differs from the reviewed plan")
    # Compare the validated labels in order without altering the recording.
    lines = [line.strip() for line in lines]
    saved_line = next_label(lines, "Saved plan SHA256:")
    applied_line = next_label(lines, "Applied plan SHA256:")
    revision = review_revision(lines)

    starts = [line for line in lines if line.startswith("> atmos atlantis up")]
    if len(starts) != 1 or starts[0] not in ["> atmos atlantis up", "> atmos atlantis up --dev"]:
        fail("Expected one Atlantis startup command")
    resume = "Demo stopped. Run " + starts[0][2:] + " to resume."

    ordered = [
        starts[0],
        "Stack local: emulator.gitea, emulator.atlantis-aws (Floci), container.atlantis",

        "> atmos atlantis validate",
        "✓ Atlantis saved the demo-hello plan",
        "Gitea PR #1: Change demo greeting",
        "Revision: " + revision,
        "stacks/deploy/demo.yaml: Hello from Atlantis -> Reviewed locally",
        "Ran Plan for project: `demo-hello` dir: `.` workspace: `default`",
        '+ message = "Reviewed locally (demo)"',
        saved_line,

        "> atmos atlantis approve --revision=" + revision,
        "Review #1 by reviewer: APPROVED " + revision,
        "PR comment: atlantis apply -p demo-hello",
        "Ran Apply for project: `demo-hello` dir: `.` workspace: `default`",
        applied_line,
        "qa-hello: no plan, no apply",

        "> atmos atlantis down",
        resume,
    ]

    last = lines.index("> grep 'name:' atlantis.yaml")
    for line in ordered:
        if line.startswith("Demo stopped."):
            if "✓ " + line in lines:
                line = "✓ " + line
        if line not in lines or lines.index(line) <= last:
            fail("Missing or out-of-order stack evidence: " + line)
        last = lines.index(line)

    forbidden = (
        r"(?i)authorization:|bearer |token |secret|https?://[^/ ]+@" +
        r"|Ran (Plan|Apply) for project: `qa-hello`"
    )
    if regex.search(forbidden, text):
        fail("Unexpected credentials or QA activity")
