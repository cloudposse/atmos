"""Replay only summaries emitted by a completed, explicitly reviewed lab run."""
casts = module.load("../../casts.star")
config = casts.demo_config("examples/atlantis/repo-config", fixture = "atlantis")
fixture = config["working_directory"]
exec.run(["git", "init", "--quiet"], working_directory = fixture, env = {"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"})
config["defaults"]["simulate"]["rate"] = "19ms"
config["defaults"]["cast"]["width"] = 132
rec = cast.recorder(title = "Review and apply a saved Atlantis plan in local Gitea", **config)

rec.comment("Generate both projects")
rec.run("atmos atlantis generate repo-config", expect = "Generated atlantis.yaml with 2 projects.")
rec.run("grep -E 'name:|run:' atlantis.yaml", expect = ["demo-hello", "qa-hello"])
rec.run("atmos atlantis generate repo-config --label=atlantis:true", expect = "Generated atlantis.yaml with 1 project.")
rec.run("grep 'name:' atlantis.yaml", expect = "demo-hello", reject = "qa-hello")

# The label filter above is a preview. The live lab always seeds both projects.
rec.comment("Run both projects locally and change only demo")
recording = "../../.context/atlantis-recording/"
plan = fs.read_file(recording + "validate")
revision = plan.splitlines()[0].split()[-1]
if not regex.search(r"^[0-9a-f]{40}$", revision):
    fail("Capture the reviewed PR first. See examples/atlantis/README.md.")
def replay(action, expect, args = ""):
    rec.run("cat ../../atlantis-recording/" + action, display = "atmos lab " + action + args, expect = expect, interval = "2s")

replay("up", "Running locally: atlantis, gitea")
replay("validate", [revision, "Saved plan SHA256", "Ran Plan for project: `demo-hello`"])
rec.comment("Approve the reviewed revision and apply its saved plan")
replay("approve", [revision, "Reviewed locally (demo)", "qa-hello: no plan, no apply, no state"], " --revision=" + revision)
replay("down", "0 containers, 0 networks, 0 volumes")
rec.generate()
