"""Record real generation, then replay the sanitized output of one reviewed stack.

After setup, export ATLANTIS_RECORD=true in examples/atlantis. Run up, validate,
review the plan, approve the exact revision, then run down and unset the variable.
From demo/casts, run atmos casts generate examples atlantis repo-config followed
by atmos casts validate examples atlantis repo-config. Neither repeats the apply.
"""

casts = module.load("../../casts.star")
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
revision = fs.read_file(recording + "validate").splitlines()[0].split()[-1]
if not regex.search(r"^[0-9a-f]{40}$", revision):
    fail("Capture the reviewed PR first. See examples/atlantis/README.md.")

def replay(action, expect, args = ""):
    """Play the actual command summary without approving a second time."""
    rec.run(
        "cat ../../atlantis-native-recording/" + action,
        display = "atmos atlantis " + action + args,
        expect = expect,
        interval = "2s",
    )

replay("up", ["emulator.gitea", "emulator.atlantis-aws (Floci)", "container.atlantis"])
replay("validate", [revision, "Saved plan SHA256", "Ran Plan for project: `demo-hello`"])
rec.comment("Approve this revision and apply its saved plan")
replay(
    "approve",
    [revision, "Reviewed locally (demo)", "qa-hello: no plan, no apply, no state"],
    " --revision=" + revision,
)
replay("down", "0 containers, 0 networks, 0 volumes")
rec.generate()
