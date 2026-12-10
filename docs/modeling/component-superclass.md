Atmos Pro · state model

# Component superclass

1 / 10

## General component type state machine

v1 · four states · operations as edges

Infrastructure as code maps source onto infrastructure. Hold the source constant, and the only question left is where that mapping stands against what actually exists. That is what these states describe. Each component type manages a different kind of infrastructure, so each implements the operations differently, but the machine they move through is the same.

```
---
config:
  layout: elk
---
stateDiagram-v2
    [*] --> Unknown

    Unknown --> InSync : plan ok, no diff | apply ok
    Unknown --> OutOfSync : plan ok, diff | destroy ok
    Unknown --> Failed : any error

    InSync --> InSync : plan ok, no diff | apply ok, noop
    InSync --> OutOfSync : plan ok, diff | destroy ok
    InSync --> Failed : any error

    OutOfSync --> InSync : apply ok | plan ok, no diff
    OutOfSync --> OutOfSync : plan ok, diff | destroy ok
    OutOfSync --> Failed : any error

    Failed --> InSync : apply ok | plan ok, no diff
    Failed --> OutOfSync : plan ok, diff | destroy ok
    Failed --> Failed : any error
```

InSync actual = desired OutOfSync actual ≠ desired Failed last operation errored Unknown no observation yet

### Operations and the edges they produce

| Operation | Question it answers | ok leads to | error leads to |
| --- | --- | --- | --- |
| plan | Does actual match desired? | `InSync` if no diff, `OutOfSync` if diff | `Failed` |
| apply | Make actual match desired | `InSync` | `Failed` |
| destroy | Remove actual | `OutOfSync`: the source still declares it | `Failed` |

### Which operations each component type has

| Operation | Terraform | Helm | Helmfile | Kubernetes | Packer | Ansible | Container |
| --- | --- | --- | --- | --- | --- | --- | --- |
| plan | `plan` | `diff` | `diff` | `diff` / `plan` | emulated artifact for current source exists? name from `inspect` + content hash, or HCP Packer fingerprint | `playbook --check --diff` | emulated image for current commit in registry? tag or provenance attestation via `buildx imagetools inspect` |
| apply | `apply` / `deploy` | `apply` / `deploy` | `apply` / `sync` | `apply` / `deploy` | `build` | `playbook` | `build` + `push` |
| destroy | `destroy` | `delete` | `destroy` | `delete` | emulated remove artifact via platform API (deregister AMI, HCP revoke) | emulated teardown playbook with `state: absent`. It must be authored, not derived | emulated remove tag via registry API. `rmi` is local only |

emulated the tool has no such command. Atmos Pro answers the question on top of it. `plan` reduces to "does an artifact for the current source already exist?" and `destroy` to "remove that artifact" for build-style types.

Container's `up` / `down` / `start` / `stop` are runtime operations on an instance, not reconciliation. They are outside this superclass. They need their own model.

### Operations never appear as states

Each edge is `operation outcome`. "Running" is a property of the operation, tracked by whoever runs it, not a condition of the component.

### Approval is a gate on `apply`, not a state

Whether an `apply` may start from `OutOfSync` is a workflow-layer policy. The component stays `OutOfSync` until the apply succeeds.

### `Failed` says nothing about sync

Failures are often external (credentials, rate limits, flaky providers). `Failed` exits to `InSync` or `OutOfSync` purely on the next successful operation's result.

### `destroy ok` leads to `OutOfSync`

Config still declares resources, actual is now nothing. No separate destroyed state: destroying is another way of being out of sync. When a change removes the component, the source moves. Slide 2 covers that case, and there `destroy` lands in `InSync`.

## Code change state machine

v3 · one commit × one component · commit and base held constant · simplified view of slide 3

Slide 1 held the source constant. This machine models what happens when it moves: one instance per commit per affected component. It enters `Pending` once the change set admits it, when its dependencies are ready (slide 4), and waits in `Blocked` while a dependency failed. It never looks at the infrastructure itself. It asks the component (slide 1) to `plan`, `apply` or `destroy`, and every edge label names the state the component lands in.

```
---
config:
  layout: elk
---
stateDiagram-v2
    [*] --> Pending : dependencies ready
    Pending --> Blocked : dependency failed, declined or cancelled
    Blocked --> Pending : dependency retried
    Blocked --> Cancelled : closed or pushed

    Pending --> NoChanges : plan → InSync
    Pending --> HasChanges : plan → OutOfSync
    Pending --> Failed : plan → Failed
    HasChanges --> WaitingApproval : apply/destroy requested
    WaitingApproval --> Applied : approved · apply/destroy → InSync
    WaitingApproval --> Failed : approved · apply/destroy → Failed
    WaitingApproval --> Declined : declined
    Failed --> Pending : retry, if no newer commit applied
    WaitingApproval --> Pending : approve, plan older than plan_ttl

    Pending --> Superseded : newer commit applied
    HasChanges --> Superseded : newer commit applied
    WaitingApproval --> Superseded : newer commit applied

    Pending --> Cancelled : closed or pushed
    HasChanges --> Cancelled : closed or pushed
    WaitingApproval --> Cancelled : closed or pushed
    Failed --> Cancelled : closed or pushed

    NoChanges --> [*]
    Applied --> [*]
    Declined --> [*]
    Superseded --> [*]
    Cancelled --> [*]
```

Pending admitted by the change set once its dependencies are ready, not yet planned Blocked a dependency failed, or ended declined or cancelled · held until someone retries it NoChanges plan found nothing to do · final HasChanges component OutOfSync · rests until an event asks to apply. With `policy.destroy: false`, the default, nothing asks for a destroy WaitingApproval plan awaits approval Applied apply/destroy succeeded · final Failed component Failed · final once Atmos Pro applies a newer commit Declined someone refused the approval · final Superseded Atmos Pro applied a newer commit · final Cancelled someone closed the pull request, or pushed a newer commit to it · final

### Each state: what it reads, what it runs, what the outside does to it

| State | Reads from slide 1 | Asks slide 1 to run | Newer commit applied | Pull request closed or pushed again |
| --- | --- | --- | --- | --- |
| Pending | nothing: the commit is not planned yet | `plan` | `Superseded` | `Cancelled`. A plan already running finishes and Atmos Pro cancels its result |
| Blocked | nothing: a dependency in the set failed, or ended declined or cancelled | nothing until someone retries that dependency | stays. Once released, `Pending` drops it | `Cancelled` |
| NoChanges | `InSync` | nothing: final | stays | stays |
| HasChanges | `OutOfSync` | `apply` / `destroy` via WaitingApproval, when an event asks. Never a destroy with `policy.destroy: false`, the default | `Superseded` | `Cancelled` |
| WaitingApproval | nothing: waiting for approval | `apply` / `destroy` once approved. `plan` again if the plan is older than `plan_ttl` at approval | `Superseded`. Atmos Pro drops the pending approval | `Cancelled` |
| Failed | `Failed` | `plan` on retry, only until Atmos Pro applies a newer commit | stays. Retry is no longer possible | `Cancelled` |
| Applied | `InSync` | nothing: final | stays | stays |
| Declined | nothing: someone refused the approval | nothing: final | stays | stays |
| Superseded | nothing: Atmos Pro applied a newer commit | nothing: final | — | — |
| Cancelled | nothing: someone closed the pull request or pushed a newer commit to it | nothing: final | — | — |

### Edges read as `operation → component state`

The left side is what this machine asks the component to do. The right side is the result it reads. Per-type differences (Packer's emulated plan, Ansible's `--check`) stay entirely inside slide 1.

### Three outside events

A dependency in the same change set decides `Blocked`. It holds the change while the dependency stays failed, declined or cancelled. It releases it when someone retries the dependency (question 12). `newer commit applied` supersedes a change that is not applied yet. Commits on the default branch queue, and only an applied newer commit replaces an older one. `closed or pushed` cancels a change when its pull request closes or gets a newer push: on a pull request only the latest push counts. A running plan finishes first. Then Atmos Pro cancels its result.

### `apply` and `destroy` have one entry: WaitingApproval

The machine treats both the same: same states, same arcs. The machine does not encode who approves or how. It only requires that approval happens before anything changes infrastructure.

### Only Failed, Blocked and WaitingApproval can return

`Blocked` returns to `Pending` when someone retries its dependency. `Failed` retries through `Pending` until Atmos Pro applies a newer commit. After that it is final. `WaitingApproval` returns to `Pending` when someone approves a plan older than `plan_ttl`: the plan runs again and waits for a new approval. `NoChanges` is final: with the commit and base held constant, a second plan finds the same. `Declined` is final: to try again, push a new commit.

### Commit and base are constants

An instance has one fixed commit and one fixed base. A base that moves under a plan is slide 3's job: there a reset plans the commit again.

### "Desired" is the code at a commit

Decided. Desired is what the code says at a commit. For a change set that is the set's commit. For drift detection it is the instance's `actual` commit at the moment the run starts. See question 5 on slide 7.

### Applied and NoChanges are history

`Applied` means the change reached the infrastructure. A newer commit does not undo that. `NoChanges` means this commit needed nothing. A newer commit landing later does not make that wrong. Slide 3 agrees: `applied` has no reset, and `noch` resets only when an *older* commit lands after the plan.

### Drift detection is not a change

Drift detection plans each component individually, at its `actual` commit: slide 1's machine with the source held constant. It runs no `describe affected` and creates no change set, so this machine never starts. Remediation applies the ref the detecting run used, `actual` at that moment: the one apply of a commit that Atmos Pro already applied.

### `destroy` lands in InSync here

On this slide `destroy` runs because the change removed the component, so desired is "nothing" and a successful destroy makes actual match it. Slide 1's `destroy ok → OutOfSync` is the other case, where the config still declares the component.

### An instance marked `deleted` converges

When `describe affected` marks the instance `deleted: true`, its plan is a destroy plan and the event's `apply` runs `destroy`, through the same `WaitingApproval` (question 11). With `policy.destroy: false`, the default, nothing asks for the destroy, so the change rests in `HasChanges` and the pending destroy stays visible. With `true`, it needs approval like any apply (question 14).

### Slide 3 is the reference

This machine is a simplified view of slide 3 for one commit. Slide 3's net adds what this view omits: `actual` and its epoch, the lock, resets when `actual` moves, and drift runs. The two stay in sync.

## Commit sequence

v1 · colored Petri net · one component · commits A → B → C

Slide 2 held the commit and its base constant. Here the component is constant and commits keep arriving. Every plan reads two things: the commit and `actual`. The second is the latest successfully applied commit, plus an epoch that counts failed apply attempts since Atmos Pro applied that commit. When `actual` moves, a reset returns every open plan made against the old value, and `start_plan` plans it again. `drop` moves a commit older than `actual` to superseded. A no-op result for an older commit and an approval decision stay as they are. Several changes can wait for approval at once. No change ever sends an event to another.

```
colset C = with A | B | C;     (* commits, ordered A < B < C *)
colset A = product C * INT;    (* actual: (last applied commit, epoch); c = null from initial_commit until the first apply *)
colset I = string;             (* instance name *)
colset R = C option;           (* NONE = never seen; SOME r = removed by commit r. NONE is older than every commit *)
colset P = product C * A * BOOL timed; (* (commit, actual it was planned against, delete), stamped when made; only approve reads the stamp *)
var k, j : C;  var i : I;  var r : R;  var a, p : A;  var d : BOOL;   (* a.c = commit, a.e = epoch *)
fun deleted (k) : BOOL         (* describe affected marks the instance deleted: true at k (question 11) *)
(* k > c and k = c as defined on slide 6; k < c = not (k > c orelse k = c); k >= c = not (k < c) *)
(* every commit k > null: an instance Atmos Pro never applied accepts any commit *)
val ttl : TIME;                (* plan_ttl of the instance's stack; no limit when omitted (question 14); age = now - stamp *)

place sha_pool     : C = 1`B ++ 1`C
place pending      : C
place planning     : P            (* (commit, actual the plan started from) *)
place actual       : A = 1`(A,0)  (* no token while the instance does not exist, or while an apply runs: the lock *)
place instance     : I = 1`x      (* instances that exist; x is this component, A is applied *)
place instance_pool : I * R       (* instances that do not exist: (i, NONE) never seen, (i, SOME r) removed by r. Empty here *)
place noch         : P
place changes      : P
place waiting      : P
place approved     : P
place applying     : P
place superseded   : C
place applied      : C
place declined     : C
place cancelled    : C
place plan_failed  : C
place apply_failed : C

trans commit                   : sha_pool k, instance i    -> pending k, instance i   (* the instance exists; fired by the change set (slide 4) once k's dependencies are ready *)
trans initial_commit [k > r]  : sha_pool k, instance_pool (i,r) -> pending k, instance i, actual (null, 0)   (* first commit of the instance, or newer than its removal *)
trans drop_removed   [k < r]  : pending k, instance_pool (i,r)  -> superseded k, instance_pool (i,r)  (* older than the removal *)
trans drop        [k < a.c]   : pending k, actual a       -> superseded k, actual a
trans start_plan  [k >= a.c]  : pending k, actual a       -> planning (k,a,deleted k), actual a
trans drift  [a.c <> null]    : actual a                  -> pending a.c, actual a   (* drift run: start_plan plans the applied commit again *)
trans plan_noch                : planning (k,p,d)            -> noch (k,p,d)
trans remove_noch [d, p = a]   : noch (k,p,d), actual a, instance i -> noch (k,p,d), instance_pool (i, SOME k)   (* deleted, nothing to destroy; read noch; not drawn *)
trans plan_ch                  : planning (k,p,d)            -> changes (k,p,d)
trans plan_err                 : planning (k,p,d)            -> plan_failed k
trans request                  : changes (k,p,d)             -> waiting (k,p,d)
trans approve       [age <= ttl] : waiting (k,p,d)            -> approved (k,p,d)
trans approve_stale [age > ttl] : waiting (k,p,d)            -> pending k
trans decline                  : waiting (k,p,d)             -> declined k
trans start_apply [p = a]      : approved (k,p,d), actual a  -> applying (k,a,d)
trans apply_ok   [not d]       : applying (k,a,d)            -> applied k, actual (k, 0)
trans apply_ok_destroy [d]     : applying (k,a,d), instance i -> applied k, instance_pool (i, SOME k)   (* converge destroy: no actual token returns *)
trans apply_err                : applying (k,a,d)            -> apply_failed k, actual (a.c, a.e+1)
trans reset_noch  [p <> a, k >= a.c]
                               : noch (k,p,d), actual a      -> pending k, actual a
trans reset_ch    [p <> a]  : changes (k,p,d), actual a   -> pending k, actual a
trans reset_wait  [p <> a]  : waiting (k,p,d), actual a   -> pending k, actual a
trans reset_ok    [p <> a]  : approved (k,p,d), actual a  -> pending k, actual a
trans retry_plan  [k >= a.c]  : plan_failed k, actual a   -> pending k, actual a
trans retry_apply [k >= a.c]  : apply_failed k, actual a  -> pending k, actual a

(* fired from outside while the pull request is closed, or a newer commit was pushed to it *)
trans cancel_pend              : pending k                 -> cancelled k   (* not drawn *)
trans cancel_ch                : changes (k,p,d)             -> cancelled k
trans cancel_wait              : waiting (k,p,d)             -> cancelled k
trans cancel_ok                : approved (k,p,d)            -> cancelled k
trans cancel_pf                : plan_failed k             -> cancelled k
trans cancel_af                : apply_failed k            -> cancelled k
```

main flow reads or writes `actual` reset: a stale plan returns to `pending` cancel transitions fire from outside: someone closed the pull request, or pushed a newer commit to it

### How to read it: a colored Petri net

Unlike slides 1, 2 and 4, this is not a state machine. A state machine has one current state. A Petri net has **places** holding any number of **tokens**, and **transitions** that move them. Several commits can be in flight at once, each as its own token. In a *colored* net every token carries a value of a declared type. Because of this, one net handles any number of commits, not one copy per commit.

| Element | Drawn as | Meaning | In this net |
| --- | --- | --- | --- |
| Place | ellipse | Holds tokens. The tokens in all places together are the state of the system. | `pending`, `actual`, `changes`, … |
| Token and color | value inside a place | One piece of state. Its color is its data type, declared as a `colset`. | a commit `k`, or a pair `(k,p,d)` |
| Transition | rectangle | An event. It fires when every input place has a matching token and the guard holds. Firing is atomic. | `plan_ch`, `approve`, `start_apply`, … |
| Arc | arrow between a place and a transition | An input arc consumes a token, an output arc produces one. The inscription says which value. | `k`, `(k,a,d)` |
| Read arc | double-headed arrow | Consume a token and return the same one: the transition looks without changing it. | every double-headed teal arc. `start_apply` takes the token, `apply_ok` and `apply_err` return it |
| Guard | `[ … ]` under a transition | An extra condition on the values bound by the arcs. | `[k < a.c]`, `[p ≠ a]` |
| Initial marking | multiset next to a place | Tokens present at the start. | ``1`(A,0)`` in `actual`, ``1`B ++ 1`C`` in `sha pool` |

### Places

| Place | Token | Meaning | Slide 2 counterpart |
| --- | --- | --- | --- |
| sha pool | `k` | commits that did not arrive yet | — |
| pending | `k` | not planned yet, a reset returned it, or someone retries it | `Pending` |
| planning | `(k,p,d)` | a plan is running against `p`, the `actual` it started from. When Atmos Pro makes the result, it stamps the result with that time | `Pending`, inside the `plan` edge |
| actual | `a` | `(c, e)`: the latest successfully applied commit, and an epoch: 0 when Atmos Pro applied it, +1 for every failed apply since. `c` is null from `initial_commit` until the first apply. One token while the component exists. An apply holds the token while it runs | slide 1 status |
| instance | `i` | the instances that exist now, by name. `commit` reads it | — |
| instance_pool | `(i, r)` | the instances that do not exist now: `(i, NONE)` if never seen, `(i, SOME r)` if commit `r` removed it. Every instance name is in exactly one of `instance` and `instance_pool` | — |
| noch | `(k,p,d)` | planned against `p`, nothing to do | `NoChanges` |
| changes | `(k,p,d)` | planned against `p`, waiting for an apply/destroy request | `HasChanges` |
| waiting | `(k,p,d)` | apply/destroy requested, waiting for approve or decline | `WaitingApproval` |
| approved | `(k,p,d)` | approved, waiting for the lock | `WaitingApproval`, inside the `approved` edge |
| applying | `(k,a,d)` | an apply is running and holds the `actual` token | inside the `approved · apply` edge |
| applied | `k` | applied successfully | `Applied` |
| declined | `k` | the approval decision was a refusal | `Declined` |
| superseded | `k` | Atmos Pro applied a newer commit first | `Superseded` |
| cancelled | `k` | someone closed the pull request, or pushed a newer commit to it | `Cancelled` |
| plan_failed | `k` | the plan errored. `actual` unchanged | `Failed` |
| apply_failed | `k` | the apply errored. Same commit in `actual`, epoch raised | `Failed` |

### Transitions

| Transition | Takes | Guard | Gives | Meaning |
| --- | --- | --- | --- | --- |
| commit | `k` from sha pool, reads `i` from instance | — | `k` to pending | a commit of an instance that exists arrives. It does not wait for the lock. In a change set, only once its dependencies are ready (slide 4) |
| initial_commit | `k` from sha pool, `(i, r)` from instance_pool | `k > r` | `k` to pending, `i` to instance, `(null, 0)` to actual | the first commit of an instance, or a commit newer than its removal. It creates the `actual` token |
| drop_removed | `k` from pending, reads `(i, r)` from instance_pool | `k < r` | `k` to superseded | older than the removal: no plan runs, so an old change cannot create the component again |
| drop | `k` from pending, reads `a` | `k < a.c` | `k` to superseded | older than `actual`: no plan runs |
| start_plan | `k` from pending, reads `a` | `k ≥ a.c` | `(k,a,d)` to planning, with `d = deleted k` | a plan starts running against the current `actual`. It also plans a commit equal to `actual`, and that plan finds nothing unless the infrastructure drifted |
| drift | reads `a` | `a.c ≠ null` | `a.c` to pending | a drift run: the applied commit enters `pending`, and `start_plan` plans it again, for this component only. No change set. It cannot fire for an unknown or removed component, because `actual` has no token |
| plan_noch / plan_ch | `(k,p,d)` from planning | — | `(k,p,d)` to noch / changes | plan found nothing to do / changes |
| remove_noch | reads `(k,p,d)` from noch, `a` from actual, `i` from instance | `d`, `p = a` | `(i, SOME k)` to instance_pool | `describe affected` marks the instance `deleted` at `k`, and the destroy plan found nothing to destroy. It records the removal without an apply. It takes `actual` like `start_apply`, so it waits for the lock. Not drawn |
| plan_err | `(k,p,d)` from planning | — | `k` to plan_failed | plan errored |
| request | `(k,p,d)` from changes | — | `(k,p,d)` to waiting | apply/destroy requested |
| approve | `(k,p,d)` from waiting | plan younger than `plan_ttl` | `(k,p,d)` to approved | the approval comes while the plan is fresh |
| approve_stale | `(k,p,d)` from waiting | plan older than `plan_ttl` | `k` to pending | the same yes, given to a stale plan: plan again, then wait for a new approval |
| decline | `(k,p,d)` from waiting | — | `k` to declined | the approval decision was a refusal. Never re-planned |
| start_apply | `(k,p,d)` from approved, `a` from actual | `p = a` | `(k,a,d)` to applying | the apply starts and takes the lock. Only a plan against the current `actual` can start |
| apply_ok | `(k,a,d)` from applying | `not d` | `k` to applied, `(k, 0)` to actual | applied. The lock returns with the new commit |
| apply_ok_destroy | `(k,a,d)` from applying, `i` from instance | `d` | `k` to applied, `(i, SOME k)` to instance_pool | a converge destroy succeeded (question 11). No token returns to `actual`: this transition removes the component |
| apply_err | `(k,a,d)` from applying | — | `k` to apply_failed, `(a.c, a.e+1)` to actual | apply errored. The lock returns with a new epoch, so a reset returns every open plan |
| reset_noch | `(k,p,d)` from noch, reads `a` | `p ≠ a` and `k ≥ a.c` | `k` to pending | an older commit, or a failed apply, landed after the plan: the empty result may be wrong now |
| reset_ch / reset_wait / reset_ok | `(k,p,d)` from changes / waiting / approved, reads `a` | `p ≠ a` | `k` to pending | the plan is stale. `drop` or a new plan decides what happens next |
| retry_plan / retry_apply | `k` from plan_failed / apply_failed, reads `a` | `k ≥ a.c` | `k` to pending | retry after an error. Once Atmos Pro applies a newer commit, the failure is final |
| cancel_pend / cancel_ch / cancel_wait / cancel_ok / cancel_pf / cancel_af | the commit from pending / changes / waiting / approved / plan_failed / apply_failed | — | `k` to cancelled | they fire from outside: someone closed the pull request, or pushed a newer commit to it |

### Your rules, played on A → B → C

| Step | What fires | Result |
| --- | --- | --- |
| B and C arrive | `commit`, `start_plan` and `plan_ch` for each, against A | after `request`, `waiting` holds `(B,A)` and `(C,A)`. Both wait for approval |
| older applied first | `approve`, `start_apply` and `apply_ok` on B | `actual` = B. `(C,A)` now has `p ≠ a`, so `reset_wait` returns C to `pending`, and `start_plan` plans it again against B. Not superseded. |
| newer applied first | `approve`, `start_apply` and `apply_ok` on C | `actual` = C. `reset_wait` returns B to `pending`, and `drop` moves it to `superseded` because B \< C. No plan runs for it. |
| a plan outlives an apply | `start_plan` on C against A. Atmos Pro applies B while C's plan runs | `plan_ch` lands `(C,A)` with `p ≠ a`, so `reset_ch` returns C, and `start_plan` plans it again against B. |
| a no-op stays a no-op | `plan_noch` on B against A, then Atmos Pro applies C | `actual` = C. `(B,A)` has `p ≠ a`, but B \< C, so `reset_noch` cannot fire. B stays in `noch`: final, not superseded. |
| a revert lands late | C reverts B. `plan_noch` on C against A, then Atmos Pro applies B | `actual` = B and C > B, so `reset_noch` returns C to `pending`. Its new plan against B finds the revert to apply. |
| a failed apply is overtaken | `apply_err` on B, then Atmos Pro applies C | `retry_apply` needs B > C, which is false. B stays in `apply_failed`: final as failed. |
| a new push | B waits for approval. Someone pushes D to the same pull request | `cancel_wait` moves B to `cancelled`. D arrives as a new commit and starts a new change set. |

### Conditions, not moments

This net says when a transition can fire, not when Atmos Pro checks it. The moments come from `atmos.yaml`, GitHub workflow triggers and the database. See slide 5.

### The set decides when a commit arrives

Decided for now. This net knows one component only, so it has no dependency order. In a change set, `commit` fires only when slide 4's `start` does: once every dependency is `ready`. A child that waits or is `blocked` is not in this net yet. Modelling dependencies inside this net is question 27.

### A plan is valid only against the `actual` it started from

`start_plan` writes the current `actual` into the token, and every plan result carries it as `p`. A plan takes time: if `actual` moves while it runs, the result lands with `p ≠ a` and a reset returns it. The guard `p = a` on `start_apply` mirrors the resets' `p ≠ a`, so a stale approval cannot start.

### The lock is the `actual` token

`start_apply` takes the token from `actual`, and only `apply_ok` or `apply_err` returns it. While an apply runs, nothing that reads `actual` can fire: no plan starts, and no reset, drop or retry happens. Plans already running finish and land stale. The resets catch them once the token is back. Two applies on one component can never overlap.

### No events between changes

Changes never notify each other. Each compares itself with `actual`, and a reset or `drop` becomes enabled on its own. This replaces the "older applied" and "newer applied" events. The only event from outside is a cancel.

### An older commit is never planned again

`drop` and `start_plan` both read `actual` and exclude each other. A commit in `pending` older than `actual` goes straight to `superseded`. One equal to it or newer starts a plan. `start_plan` plans a commit equal to `actual` again, like a drift run, and the plan finds nothing to do unless the infrastructure drifted. That covers a reset commit that was overtaken and a commit that arrives already outdated. `actual` itself never moves when `plan_noch` fires: it stays the last successful apply.

### `noch` is final unless an older commit lands

A newer apply cannot make "nothing to do" wrong for an older commit, so `reset_noch` needs `k ≥ a.c`. It fires only when the infrastructure moved under the plan without overtaking the commit. This happens when Atmos Pro applies an older commit later, as in a revert, or when a failed apply raised the epoch. One place is enough. The guard decides finality.

### A plan goes stale before approval, never after

A plan is stale when `actual` moved or when it is older than `plan_ttl`. The moved `actual` is the resets' job. Atmos Pro checks age only when someone approves: `approve_stale` plans again, and the new plan waits for a new approval. `noch` never goes stale, and Atmos Pro never plans an approved plan again because of its age. `plan_ttl` is a per-stack setting in `policy`. When `policy` omits it, there is no limit (question 14).

### Approved, then `actual` moves: the approval is reset

Age never invalidates an approval, but a moved `actual` does. `reset_ok` returns the commit to `pending`. `start_plan` plans it again against the new `actual`, and it needs a new approval. Applying the old plan would change infrastructure it was not made against. Terraform itself refuses a saved plan whose state changed.

### `declined` is never reset

A decision stays final even when `actual` moves. To try a declined change again, it has to return as a new commit.

### Failures re-plan only while still newer

`plan_err` leaves `actual` as it was. `apply_err` returns it with the epoch raised. A retry returns the commit to `pending`, the same entry as a new commit or a reset. `start_plan` plans it again against the current `actual`. Both retries need `k ≥ a.c`: once Atmos Pro applies a newer commit, the failure is final.

### A failed apply invalidates every open plan

A partial apply can change the infrastructure without changing the commit in `actual`. `apply_err` raises the epoch instead, so a reset returns every plan recorded against the old `(c, e)`, and `start_plan` plans it again against the real state. A boolean dirty flag would miss a second failure in a row, but the epoch does not. `apply_ok` starts the epoch at 0 for the new commit, so an old `(c, e)` can never return to revive a stale plan. Atmos Pro can plan and apply a commit equal to `actual` again (P11). This net accepts a second apply of the same change (question 1).

### Cancel takes only commits that wait

The cancel transitions fire from outside while the pull request is closed, or after someone pushes a newer commit to it. They take commits that wait: in `pending`, `changes`, `waiting`, `approved`, `plan_failed` or `apply_failed`. A plan or an apply in flight finishes first, and a cancel transition takes its result when it lands. `cancel_pend` (not drawn) covers a commit that entered `pending` while another apply holds the lock, so a closed pull request never starts a new plan. Slide 4 alone cancels children that the set did not admit yet.

### A fresh plan stands for the apply

Apply plans again today. Until plan storage exists (question 22 on slide 7), this net treats a fresh plan as what the apply will do. A fresh plan is not stale, started from the current `actual`, and is younger than `plan_ttl` when one exists. `start_apply [p = a]` and `approve [age ≤ ttl]` are what make that assumption safe.

### Drift is a plan of the applied commit

`drift` is a drift run for this one component: it puts `a.c` into `pending`, and `start_plan` plans it against `a`, with no change set. No drift ends in `noch`. Drift ends in `changes`. Remediation is the ordinary path through `request`, approval and `start_apply [p = a]`, so it applies the ref the drift run used. If Atmos Pro applies a newer commit first, the reset sends the token to `pending` and `drop` ends it: no rollback. A stale approval or a raised epoch sends it to `pending`, and `start_plan` plans it again. If the drift is still there, the plan shows changes again.

### The instance lifecycle: instance_pool and instance

Decided. An instance name is in `instance_pool` while the instance does not exist, and in `instance` while it does. The first commit that declares it fires `initial_commit`: the name moves to `instance`, and the transition creates `actual (null, 0)`. A converge destroy ends with `apply_ok_destroy`: the name returns to `instance_pool` with the removal commit, and no token returns to `actual`. `commit` reads `instance`, and `drift` reads `actual`, so neither fires for an instance that does not exist. `drop_removed` ends a change older than the removal, so it cannot create the component again. A commit newer than the removal fires `initial_commit` again. Infrastructure that existed before onboarding gets its starting `actual` from the inventory, as initial marking, not as a transition. A commit older than the removal that arrives after it stays in `sha_pool`: slide 4 does not admit it.

### The `deleted` flag

Decided. Every plan token carries `d`: true when `describe affected` marks the instance `deleted: true` at commit `k` (question 11). `start_plan` sets it, and it travels with the plan through approval and the apply. `apply_ok [not d]` returns `(k, 0)` to `actual`. `apply_ok_destroy [d]` returns no `actual` token and moves the instance to `instance_pool`. So exactly one of them can fire. If the destroy plan finds nothing to destroy, `remove_noch [d]` records the removal without an apply.

### The order comes from slide 6

The example orders commits A \< B \< C, but the guards use slide 6's definition. On pull request events, `k` is the pull request head (slide 4). The definition: `k > a.c` when `k` is not in `a.c`'s history (its ancestors and the commits of pull requests merged into them). `k = a.c` for the same sha. `k < a.c` as not (`k > a.c` or `k = a.c`). See question 6 on slide 7.

### Timing decides between `noch` and `superseded`

A commit with nothing to do ends in `superseded` if Atmos Pro applies a newer commit before its plan starts, and in `noch` if after. Both mean there was nothing to apply, so this net accepts the difference.

## Change set: status and outcome

v5 · keyed by commit and base · dependency order · children are slide 3 changes

An `atmos describe affected --upload` run produces or continues a change set. The commit and the base the run diffed against identify the set. A new commit or a new base means a new set. A later event with the same pair continues it (P10 on slide 6). Its children are the affected components, each one a slide 3 change. Two attributes describe the set. **Status** says whether it is still moving: `Pending`, `InProgress` or `Completed`. **Outcome** says how it ended: `Applied`, `PartiallyApplied`, `Failed` and so on.

### Child states: in transit, at rest, final

| Group | Slide 3 place | Meaning | Leaves through | Counts for the outcome as |
| --- | --- | --- | --- | --- |
| In transit a request to act is open | `pending` | not planned yet, its plan was reset, or someone is retrying it. It starts only once every dependency in the set is `ready` | `start_plan`, `drop` | — |
| `planning` | a plan is running | its result | — |  |
| `waiting` | apply/destroy requested, waiting for approve or decline | a decision, a reset, a cancel | — |  |
| `approved` | approved, waiting for the lock | `start_apply`, a reset, a cancel | — |  |
| `applying` | an apply is running | its result | — |  |
| At rest no request is open. Only an event moves it | `changes` | planned with changes. Nobody asked to apply it | `request` when an event asks for apply, `reset_ch`, a cancel | `haschanges` |
| `noch` | the plan found nothing to do | `reset_noch` | nothing: ignored, unless every child is `noch` |  |
| `plan_failed` | the plan errored | a retry while the commit is not older than `actual`, a cancel | `failed` |  |
| `apply_failed` | the apply errored | same as above | `failed` |  |
| — (not on slide 3 yet: `commit` did not fire yet) | blocked: a dependency in the set rests failed or blocked, or ended declined or cancelled, so Atmos Pro does not dispatch it. Today's Atmos Pro behaviour (`BLOCKED_BY_PARENT`) | `unblock` when someone retries that dependency. A cancel | `blocked`: never decides the outcome, its cause does |  |
| Final | `applied` | applied successfully | never | `applied` |
| `superseded` | Atmos Pro applied a newer commit first | never | `superseded` |  |
| `declined` | a human said no | never | `declined` |  |
| `cancelled` | the pull request closed unmerged, or someone pushed a newer commit to it | never | `cancelled` |  |

The set is `Pending` until the first child leaves `pending`. From then on it is `InProgress` while any child is in transit, even if resets return children to `pending`, and `Completed` once none is. A child the event did not ask to apply stops in `changes`, so a plan-only set completes. A completed set reopens only when an event moves a resting child back: `request`, a reset, or a retry.

**Dependency order** (question 12). Inside one set a child starts only after every child it depends on is `ready`. For a child asked to plan, this means planned. For a child asked to apply, this means applied, or found nothing to do. So both plan and apply wait. A child marked `deleted` waits the other way round: the children that depended on it go first. A child whose dependency fails, or ends declined or cancelled, is `blocked`. Atmos Pro holds it until someone retries that dependency, as it does today. Sets do not wait for each other.

child token counts and status read only outcome token A two-way solid arc is shorthand for two arcs: `v` in, `f(v)` out. The arcs for dependency order (`ready`, `block`, `unblock`) are on the next tab.

child token read only: the token stays `after(k)`: the children in this set that `k` waits for This figure omits the counts token, `request`, `reset`, `cancel` and `skip`. Their `ready` arcs are in the net definition.

```
colset ID  = string;                      (* a component instance *)
colset OP  = with plan | apply;           (* what the event asked; apply runs destroy for a deleted instance *)
colset K   = record id : ID * op : OP;    (* a child *)
colset R   = with haschanges | noch | failed | blocked;           (* at rest *)
colset F   = with applied | superseded | declined | cancelled;   (* final *)
colset V   = record u:INT * t:INT * h:INT * n:INT * f:INT * b:INT * a:INT * s:INT * d:INT * x:INT;
                                           (* pending, transit, each rest category, each final category *)
colset OUT = with NoChanges | Cancelled | Applied | PartiallyApplied | HasChanges
                | Superseded | Declined | NotApplied | PartiallyFailed | Failed;
val N : INT;                               (* number of children *)
var k, j : K;  var r : R;  var c : F;  var v : V;  var o : OUT;

fun after (k)      : ID ms                 (* the children of this set that k waits for: its dependencies;
                                              for a deleted k, the children that depended on it (question 24) *)
fun reached (k, r) = r = noch orelse (r = haschanges andalso #op k = plan)
fun asked (k)      = k with op = apply

(* child layer *)
place pending : K = every child
place transit : K                          (* planning, waiting, approved, applying *)
place rest    : K * R                      (* changes, noch, plan_failed, apply_failed, blocked *)
place final   : K * F
place ready   : ID                         (* children that reached what they were asked *)

(* change set state *)
place counts     : V   = 1`(N,0,0,0,0,0,0,0,0,0)
place Pending    : UNIT = if N > 0 then 1`() else empty
place InProgress : UNIT
place Completed  : OUT  = if N = 0 then 1`NoChanges else empty

(* outcome *)
place NoChanges, Cancelled, Applied, PartiallyApplied, HasChanges, Superseded,
      Declined, NotApplied, PartiallyFailed, Failed : UNIT
                                           (* NoChanges = if N = 0 then 1`() else empty *)

(* child transitions: driven by slide 3, each also updates counts *)
trans start   : pending k, counts v, ready after(k)
              -> transit k, counts start(v), ready after(k)          (* read: waits for dependencies *)
trans back    : transit k, counts v      -> pending k, counts back(v)
trans settle  : transit k, counts v
              -> rest (k,r), counts settle(r,v), ready (if reached(k,r) then 1`#id k else empty)
trans done    : transit k, counts v
              -> final (k,c), counts done(c,v), ready (if c = applied then 1`#id k else empty)
trans request : rest (k,haschanges), counts v, ready (if #op k = plan then 1`#id k else empty)
              -> transit (asked k), counts request(v)
trans cancel  [r <> noch] : rest (k,r), counts v, ready (if reached(k,r) then 1`#id k else empty)
              -> final (k,cancelled), counts cancel(r,v)
trans skip    : pending k, counts v      -> final (k,superseded), counts skip(v)
                                          (* or rest (k,noch) and ready #id k when k = a.c, P11 *)
trans reset   [r = haschanges orelse r = noch]
              : rest (k,r), counts v, ready (if reached(k,r) then 1`#id k else empty)
              -> pending k, counts reset(r,v)
trans retry   : rest (k,failed), counts v -> pending k, counts retry(v)

(* dependency order, question 12: today's BLOCKED_BY_PARENT *)
trans block   [#id j ∈ after(k), r = failed orelse r = blocked]
              : pending k, counts v, rest (j,r) -> rest (k,blocked), counts block(v), rest (j,r)
trans block_f [#id j ∈ after(k), c = declined orelse c = cancelled]
              : pending k, counts v, final (j,c) -> rest (k,blocked), counts block(v), final (j,c)
trans unblock [#id j ∈ after(k)]
              : rest (k,blocked), counts v, pending j -> pending k, counts unblock(v), pending j

(* status transitions: only read counts *)
trans open   [u(v) < N]         : Pending (), counts v    -> InProgress (), counts v
trans close  [u(v) + t(v) = 0]  : InProgress (), counts v
                                -> Completed outcome(v), X () if X = outcome(v), counts v
trans reopen [u(v) + t(v) > 0]  : Completed o, X () if X = o, counts v
                                -> InProgress (), counts v

fun start   (v)    = v with u-1, t+1
fun back    (v)    = v with u+1, t-1
fun settle  (r, v) = v with t-1, count(r)+1
fun done    (c, v) = v with t-1, count(c)+1
fun request (v)    = v with h-1, t+1
fun cancel  (r, v) = v with count(r)-1, x+1
fun skip    (v)    = v with u-1, s+1
fun reset   (r, v) = v with count(r)-1, u+1
fun retry   (v)    = v with f-1, u+1
fun block   (v)    = v with u-1, b+1
fun unblock (v)    = v with b-1, u+1
fun outcome v      =                       (* noch is ignored; b never decides, its cause does *)
  if h+f+b+a+s+d+x = 0 then NoChanges
  else if x > 0  then Cancelled
  else if f > 0  then (if h+a+s+d = 0 then Failed else PartiallyFailed)
  else if a > 0  then (if s+d = 0 then Applied else PartiallyApplied)   (* h ignored *)
  else if h > 0  then HasChanges
  else if d = 0  then Superseded
  else if s = 0  then Declined
  else NotApplied
```

### Outcome rule

| Resting and final children, ignoring `noch` (first match wins) | Outcome | "Atmos Pro" check |
| --- | --- | --- |
| no children, or only `noch` | `NoChanges` | `success` |
| any `cancelled` | `Cancelled` | `cancelled` |
| only `failed` | `Failed` | `failure` |
| `failed` plus anything else | `PartiallyFailed` | `failure` |
| `applied`, nothing `superseded` or `declined`. The outcome ignores `haschanges`, since nobody asked to apply it | `Applied` | `success` |
| `applied` plus `superseded` and/or `declined` | `PartiallyApplied` | `failure` |
| any `haschanges`, nothing applied | `HasChanges` | `success` |
| only `superseded` | `Superseded` | `neutral` |
| only `declined` | `Declined` | `failure` |
| `superseded` and `declined` | `NotApplied` | `failure` |

### Why these diagrams

### Status: a state machine

Status has real transitions, but only three states. A three-box state machine covers it completely.

### Outcome: a decision tree

Outcome is a pure function: you could discard it and recompute it from the children at any moment. A state machine would need an edge between almost every pair of outcomes, because one child changing can jump the outcome anywhere. A decision tree shows the rule, which is the only real content.

### The wiring: a Petri net

The net shows how the change set follows slide 3. Child tokens (teal) move between `pending`, `transit`, `rest` and `final`, and a counts token tallies them. The status token (purple) moves `Pending` → `InProgress` → `Completed` by reading those counts, and `close` drops an outcome token (amber) into its place. Resting children return through `request`, `reset` or `retry`. Each one reopens the set, whatever its outcome.

### Which slide 3 events the set observes

| Slide 3 transition | Change set child transition | Category |
| --- | --- | --- |
| `start_plan` | `start` | — |
| `drop` | `skip` | `superseded` |
| `reset_wait`, `reset_ok`, `approve_stale` | `back` | — |
| `plan_noch` | `settle` | `noch` (ignored by the outcome) |
| `plan_ch` | `settle`, if the child was not asked to apply | `haschanges` |
| `plan_ch` + `request` | none, if an event asked the child to apply: both fire at the same moment (slide 5) | — |
| `plan_err`, `apply_err` | `settle` | `failed` |
| `request` on a resting child | `request`: the set reopens | leaves `haschanges` |
| `reset_ch`, `reset_noch` | `reset`: the set reopens | leaves `haschanges` or `noch` |
| `retry_plan`, `retry_apply` | `retry`: the set reopens | leaves `failed` |
| `decline` | `done` | `declined` |
| `apply_ok` | `done` | `applied` |
| `cancel_pend`, `cancel_wait`, `cancel_ok` | `done` | `cancelled` |
| `cancel_ch`, `cancel_pf`, `cancel_af` | `cancel` | `cancelled` |
| `approve`, `start_apply` | none: the child stays in transit | — |
| `commit`, `initial_commit` | none: the set fires them, with `start`, when it admits the child | — |
| `drop_removed` | `skip` | `superseded`: older than the removal of the instance |
| `apply_ok_destroy` | `done` | `applied`: the destroy succeeded and removed the instance |
| `remove_noch` | none: the child stays in `noch` | — |
| `drift` | none: drift has no set | — |
| none: a dependency in the set rests `failed` or `blocked`, or ended `declined` or `cancelled` | `block`, `block_f`. The child is not on slide 3 yet | `blocked` |
| none: that dependency is `pending` again after a retry or its own `unblock` | `unblock`: the set reopens | leaves `blocked` |

### Conditions, not moments

This net says when a transition can fire, not when Atmos Pro checks it. The moments come from `atmos.yaml`, GitHub workflow triggers and the database. See slide 5.

### Outcome is live

While the set is `InProgress`, Atmos Pro computes the outcome from the children already at rest or final. With none there yet, there is no outcome to show. `NoChanges` means the set has no children, or only children with nothing to do.

### The set observes slide 3, and admits to it

The set reacts to slide 3's events for the children it tracks. It does not fire together with them. A final child never changes. A resting child changes through `request`, a reset or a retry, which reopen the set, or a cancel, which does not. The set also decides when a child enters slide 3. Its `commit` fires only with this net's `start`, once every dependency is `ready` (decided for now, question 27).

### A closed pull request or a new push cancels the set

Atmos Pro cancels every waiting or resting child except `noch`. Children still planning or applying finish first. Atmos Pro cancels them when they land, so the set completes as `Cancelled` once the last one settles. A new push is a new commit, so it starts a new set.

### Failed rests until overtaken

A failed child is at rest. A retry is possible only while the commit is not older than `actual`. Once Atmos Pro applies a newer commit, a failed child stays failed, and the set keeps its `Failed` or `PartiallyFailed` outcome.

### Status follows the counts

`open`, `close` and `reopen` only read the counts, so status can lag a child event for a moment. It is eventually correct. Nothing may gate on status in the same step as a child event.

### An empty set starts completed

With no children, the set starts in `Completed` with a `NoChanges` outcome. It never passes through `Pending`.

### `Pending` is one-way

After a child starts, the set stays `InProgress` even if resets return every child to `pending`. Work started, and a reset only means Atmos Pro must plan again. `close` takes its token from `InProgress`, so status can never skip it either, even when Atmos Pro drops every child without a plan.

### Re-running starts a new change set

A completed set reopens only through an event that moves a resting child: `request`, a reset or a retry. Re-running a component from a completed set by hand, for example an `Applied` one, always starts a new change set.

### A plan-only set completes

A child the event did not ask to apply stops in `changes`, at rest. A pull request planned against prod therefore completes with `HasChanges`. A later event with the same commit and base can ask the child to apply: `request` returns it to transit and the set reopens.

### Planned children do not make a set partial

A set where preview applied and prod only planned is `Applied`: the outcome counts what the events asked for. `PartiallyApplied` means events asked children to apply, but some ended superseded or declined.

### The check follows the set

Decided (question 18), built in, keeping today's behaviour. Each set reports one "Atmos Pro" check on its commit. The check is `action_required` while held, `in_progress` while `InProgress`, and `timed_out` when the reconciler closes a stuck set. On `Completed`, it is the conclusion in the outcome table. Blocked children count as failed, as today. A decline fails the check, as a rejected GitHub environment does today. Only `Superseded` and `Cancelled` are new. The pull request review (approve or request changes) follows the checks, as today.

### Both plan and apply wait

Decided (question 12). A child starts its plan only after each dependency in the set is `ready`. A dependency asked to plan is ready once planned, whatever the plan found (question 26, as today). A dependency asked to apply is ready once applied or found nothing to do, so the child's plan sees real outputs. Promotion is therefore "planned first", not "applied first". Sets do not wait for each other.

### Blocked keeps today's behaviour

Atmos Pro holds a child whose parent failed. Its comment lists the child under "Skipped — upstream dependency failed". A cancelled parent blocks it too. Atmos Pro does not dispatch it. It runs once someone corrects the parent. `blocked` is at rest, so a set with blocked children completes, and its outcome comes from the cause: `Failed`, `Cancelled` or `Declined`.

### Deletions in the same set

A converge `destroy` (question 11) is a child of the same set. It waits the other way round: the children that depended on the one marked `deleted` go first. How `describe affected` reports dependencies of an instance marked `deleted` needs experiments: question 24.

### Which sha is the commit

Decided, as today. The set key, `k` and `actual` use the pull request head (`pull_request.head.sha`) on pull request events, and the checked-out commit on every other event. What plan and apply run against is whatever the workflow checks out, usually GitHub's test merge. The test merge changes whenever the base moves and never lands in a branch, so it cannot be an identity. The head is stable per push and is a real commit. The pull request lookup links it to the merge commit (slide 6).

### The merge commit gets its own set

Decided. Commit and base identify a change set. The merged event continues the pull request's set when it carries the same head and base (P10 on slide 6). When it does not, it starts a new set. The push of M to the default branch starts its own set. The model accepts applying the same change twice, since the second plan finds nothing to do.

## Triggers: when Atmos Pro checks transitions

v1 · moments, not conditions · slides 3 and 4 say what may fire

Slides 3 and 4 say when a transition may fire. They do not say when anything looks. In a net, an enabled transition may fire at any time. Atmos Pro checks at specific moments. Those moments come from three places: the event map in `atmos.yaml`, the GitHub workflows a repository actually runs, and what the database holds. This slide lists the moments and what each one checks.

### In transit: checked at once

Atmos Pro checks a child immediately when it enters `pending`, `waiting` or `approved`, or when it is there when `actual` moves. Someone is already asked to act on it, so a stale condition must not wait.

### At rest or final: checked only at a moment

Atmos Pro checks a child in `changes`, `noch`, `plan_failed`, `apply_failed` or `blocked` only when one of the moments below touches its set. Until then it keeps its state, even if a guard on slide 3 already holds.

### Moments

| Moment | Comes from | Finds | Checks on slide 3 | Change set (slide 4) |
| --- | --- | --- | --- | --- |
| GitHub event with an affected upload | a GitHub workflow running `atmos describe affected --upload` on `pull_request`, `merge_group`, `release` or a push. The event map in `atmos.yaml` names the operation per stack | the set for (commit, base): created, or continued when both match (P10). its affected component instances | new children enter `pending`. Atmos Pro asks each child for its mapped operation: `plan` only, or `request` after `plan_ch` for `apply` / `destroy`. A child marked `deleted: true` gets `destroy` where the map says `apply` (question 11). With `policy.destroy: false`, the default, it gets only its plan, so it rests in `changes`. A child resting in `changes` that an event now asks to apply gets `request`. Atmos Pro checks resting children again: `reset_ch`, `reset_noch` | `open`, or `reopen` a completed set |
| Pull request pushed again, retargeted, or closed unmerged | the affected upload on `pull_request.synchronize`, `edited` with a new base, or `closed` without merge. For a closed pull request with no upload, a delayed reconcile job in Atmos Pro (Inngest) cancels instead | the earlier open sets of the same pull request | `cancel_pend`, `cancel_ch`, `cancel_wait`, `cancel_ok`, `cancel_pf`, `cancel_af`. Atmos Pro cancels a running plan or apply when its result lands | completes as Cancelled once nothing is running |
| Hold released | a draft pull request marked `ready_for_review`, or a person ticking "dispatch anyway" or "resume" in the pull request comment. Today's behaviour, kept | the held set of that pull request | `start_plan` for its `pending` children, in dependency order | children start. Until then a held set stays `Pending` |
| Run reports its result | the Atmos CLI in the plan, apply or destroy workflow, uploading its execution metadata (questions 10 and 23) | the one child the run was for | `plan_noch`, `plan_ch`, `plan_err`, `apply_ok`, `apply_ok_destroy`, `apply_err`. Then `request` if its event asked the child to apply. `remove_noch` if an instance marked `deleted` has nothing to destroy | `settle` or `done`. A ready child lets its dependents `start`. A failed one `block`s them. It may `close` the set |
| Apply ends: `actual` moves, the lock is free, or the instance leaves the model | the database, after `apply_ok`, `apply_err` or `apply_ok_destroy` on a component instance | that component's children in transit, in every set | `drop` and `start_plan` for `pending`. `reset_wait`, `reset_ok` for plans made against the old `actual`. `start_apply [p = a]` for the next approved child. After `apply_ok`, `drift` for that component (`Verify drift after apply`, on by default, as today). After `apply_ok_destroy` or `remove_noch`, `drop_removed` for pending children older than the removal, and no drift | `back` or `skip` in other sets |
| Approval decision | a reviewer of the GitHub environment protection rule. With no rule, nothing holds the run, so the approval is the same moment with no wait | one child in `waiting` | `approve [age ≤ ttl]`, `approve_stale [age > ttl]`, `decline` | `back` on a stale plan. `done` on decline, then `block_f` for its dependents |
| Retry | a person re-runs a failed child from Atmos Pro, or re-runs its workflow | one child in `plan_failed` or `apply_failed` | `retry_plan`, `retry_apply`, guarded by `k ≥ a.c` at that moment | `retry`, then `unblock` for its blocked dependents: the set reopens |
| Inventory upload | `atmos list instances` in CI with Atmos Pro configured. It uploads by itself. `--upload` is deprecated | every instance in the repository | no transition. The list decides which instances drift covers. At onboarding, it gives deployed instances their starting `actual` (initial marking) | none: no change set |
| Time or a drift request | a drift schedule in the Atmos Pro dashboard, or "run drift now" from the repository toolbar | — | Atmos Pro reads plan age only at approval. A drift run fires `drift [a.c ≠ null]` for one component: `a.c` enters `pending` and Atmos Pro plans it again, outside any change set. Remediation follows the normal path (question 17) | none: drift has no set |

### The upload is the trigger

Decided (question 13). Whatever a repository's workflows run `describe affected --upload` on, Atmos Pro handles. Which pull requests, bases and target branches count is the workflow's configuration. An apply on a pull request into a non-default branch is the user's choice. It can move `actual` off the default branch's history (slide 6). Handling GitHub events directly is future work, question 25.

### No workflow, no moment

Atmos Pro only sees the events a repository's workflows report. An event with no workflow, or a commit inside a multi-commit push, creates no moment. So Atmos Pro checks nothing for it (M4, M9 on slide 6). Two exceptions come from Atmos Pro itself: the delayed reconcile job for a closed pull request, and releasing a hold.

### Enabled is not fired

A transition whose guard holds still waits for its moment. A merged pull request's plan-only children are an example: no event touches their set again, so they rest in `changes` and the set stays Completed.

### The config decides the operation, not the moment

The event map says which operation an event asks for. Whether that event reaches Atmos Pro at all depends on the GitHub workflow triggers. A moment needs both.

### Where approvals and results come from

Approval has two sources: GitHub environments today, an Atmos Pro approval later. Atmos Pro must support both. Results arrive as execution metadata the Atmos CLI uploads from CI. Atmos Pro maps them to runs through the GitHub OIDC token. The format is question 23 on slide 7.

## Commit order: cases

v2 · decisions recorded · git histories against slide 3's guards

Slide 3 compares every commit with `actual`: `drop` needs `k < a.c`, and `start_plan`, `reset_noch` and the retries need `k ≥ a.c`. That only works if every commit gets an answer: a commit that is neither newer nor older is stuck in `pending` for good. These cases test candidate meanings of "newer" against real git histories. Apply happens from the default branch, from preview environments, and from a pull request's set when its merge event maps to `apply` (P10). When Atmos Pro checks these guards is on slide 5.

### Candidate meanings of "k is newer than a.c"

| Meaning | k is newer when | How to compute it | Weak spot |
| --- | --- | --- | --- |
| Ancestry | `a.c` is an ancestor of `k` | `git merge-base --is-ancestor` | unrelated commits are neither newer nor older |
| First-parent order | `k` comes later in the default branch's first-parent history | `git rev-list --first-parent` | defined only for commits on the default branch |
| Arrival order | the push event for `k` reached Atmos Pro later | webhook time | events can arrive late or out of order |
| Containment | older if `k` is an ancestor of `a.c`. Equal if it is `a.c` (planned again). Newer otherwise | `git merge-base --is-ancestor k a.c`, negated | Atmos Pro ignores a reset back to an older commit (M7, and rollback is question 4). Squash and rebase merges break it (P8, P9) |
| Containment + pull request lookup (decided) | as containment, and also older when `k` belongs to a merged pull request whose merge commit is `a.c` or one of its ancestors | GitHub API `GET /repos/{owner}/{repo}/commits/{k}/pulls` gives the pull request and its `merge_commit_sha`, also after a squash or rebase merge. Then `--is-ancestor merge_sha a.c` | a cherry-pick without a pull request is unrelated, so it counts as newer |

`actual`: the last applied commit the commit that Atmos Pro compares may or may not get a token rewritten away does not touch this component Time flows left to right. Lines connect parent and child.

### Default branch

### M1Linear default branch

`actual` = A. B and C arrive in order.

Is C newer than B, and both newer than A?

### M2Merge commit

A person merges a pull request with a merge commit M.

Is M newer than A? Do P1 and P2 count as covered once Atmos Pro applies M?

### M3Squash merge

S has the content of P2 but not its history (dotted: same tree).

Once Atmos Pro applies S, is P2 covered, or unrelated?

### M4Several commits in one push

B and C arrive in one push, or from a rebase merge.

Does every commit get a token, or only the head C?

### M5Events out of order

C's push event reaches Atmos Pro before B's.

Which one is newer when events arrive late?

### M6Revert

R reverts B, so R has the same content as A.

Is R newer than B by history, or equal to A by content?

### M7Rollback by reset

Atmos Pro applied B. Then someone reset the default branch back to A.

The push is `forced`, so the Atmos CLI diffs against `HEAD~1`, A's parent, not against B. The set is (A, A\~1): only components A itself changed, the same set as when A was first pushed (P10). The Atmos CLI does not report components that only B changed at all.

For now a reset reverts nothing. A revert commit does. How rollback should work is to think about: question 4.

### M8Force-push rewrite

Atmos Pro applied B. Then someone force-pushed the default branch to B'. The Atmos CLI diffs B' against `HEAD~1`, its parent.

B' is not a descendant of B. Is it newer?

### M9Commits that skip the component

This is component X. B touches only component Y, so X never gets a token for B.

Is C still compared with A correctly?

### M10Merges in sequence

Two pull requests both branch from A. Someone merges them one after the other.

M2 contains both. Is the queue order M1 then M2?

### Pull requests

### P1New push to a pull request

Someone pushes P2 while P1's change set is still open.

Atmos Pro cancels P1's set. Does anything else need an order?

### P2Rebase or force-push of a pull request

The author rebases the branch onto B and force-pushes it as P1'.

P1' is not a descendant of P1. Is it still "the latest push"?

### P3Pull request behind the default branch

The branch started at A. Atmos Pro applied B after that.

P is neither newer nor older than B. Plan P against B, or plan the merge of P into B?

### P4Default branch merged into the pull request

The author updates the branch: P2 merges B into it.

P2 contains B. Is it newer than B?

### P5Stacked pull requests

Pull request 2 uses pull request 1 as its base. Pull request 1 is not merged yet.

Q's plan also shows P's changes. Plan against `actual`, or against P?

### P6Pull request merged

P's change set is open when someone merges the pull request as M.

How does P's set end? It depends on the configuration and on when `describe affected` runs. P7 to P11 split it.

### Pull request merged into the default branch

### P7Merge commit, both directions

(a) The merge event applies P2, then the push of M arrives. (b) Atmos Pro applies M, then an event touches P2's set.

(a) Is M newer than P2? (b) Is P2 older than M?

### P8Squash merge, both directions

S has P2's content but not its history. Same two directions as P7.

(b) Once Atmos Pro applies S, is P2 older? Containment says it is newer.

### P9Rebase merge, both directions

GitHub's rebase merge replays P1 and P2 onto main as P1' and P2', new shas with the same changes.

(b) Once Atmos Pro applies P2', is P2 older? Containment says it is newer.

### P10Merge event continues the set

`pull_request.merged: apply`, and `describe affected` runs on the merged event. The event has the same head P and base as P's last push, whatever the merge strategy.

Same commit and base, so P's set continues and applies P. If main moved and the event carries a different base, a new set starts instead.

### P11Merge queue: the same commit twice

The queue applies G in its `merge_group` set. Then main moves to G, and the push of G runs `describe affected`.

If the bases differ, a new set holds G while `actual` is G. Does Atmos Pro drop it as already covered, or plan it again?

| Case | Containment | Containment + PR lookup (decided) | Status | Decision |
| --- | --- | --- | --- | --- |
| [P7](#case-P7) | works(a) M not contained in P2: newer. (b) P2 is an ancestor of M: older | workssame | covered | — |
| [P8](#case-P8) | breaks(a) S newer. (b) P2 is not an ancestor of S, so it looks newer: re-planned as if it were new | works(b) P2 belongs to a pull request merged as S, and S is `a.c`: older | decided | — |
| [P9](#case-P9) | breaks(a) P2' newer. (b) P2 is not an ancestor of P2': looks newer | works(b) P1 and P2 belong to a pull request whose merge commit is P2': both older | decided | — |
| [P10](#case-P10) | n/anot an order question | n/a— | decided | the set (P, base) continues to apply on the merged event. Atmos Pro runs the plan again only if it is stale. If the merged event carries a different base, it starts a new set. Accepted |
| [P11](#case-P11) | worksG = `a.c`: equal, so planned again | workssame | decided | Atmos Pro plans an equal commit like any other. The plan finds nothing to do, the same as a drift run with no drift |

### What each meaning says

| Case | Ancestry | First-parent order | Arrival order | Containment | Status | Decision |
| --- | --- | --- | --- | --- | --- | --- |
| [M1](#case-M1) | worksC > B > A | workssame | workssame, if events arrive in order | worksB, C not contained in A | covered | — |
| [M2](#case-M2) | worksM > A. P1, P2 are ancestors of M | worksM > A. P1, P2 are not on the branch | worksM > A | worksM newer. P1, P2 contained in M | covered | — |
| [M3](#case-M3) | dependsS > A. P2 and S unrelated | worksS > A | worksS > A | dependsS newer. P2 not contained, so it looks newer than S | see P8 | Atmos Pro can apply pull request commits (P10), so the reverse direction matters |
| [M4](#case-M4) | worksC > B > A | workssame | workssame | worksB and C newer. C covers B once applied | decided | every commit whose workflow runs `describe affected` gets a token. Atmos Pro skips a commit without a run, like M9 |
| [M5](#case-M5) | worksC > B | worksC > B | breaksB looks newer than C | worksB contained in C: dropped once Atmos Pro applies C | rules out arrival | — |
| [M6](#case-M6) | worksR > B | worksR > B | worksR > B | worksR newer | covered | order is history, not content. Slide 3 handles the revert |
| [M7](#case-M7) | dependsA \< B: dropped, no rollback | dependssame | dependsA arrives later: reverted | dependsA contained in B: dropped, no rollback | future | a forced push diffs against `HEAD~1`, so a reset reverts nothing. Rollback is question 4 |
| [M8](#case-M8) | breaksB' and B unrelated: stuck | dependsB' takes B's position: equal | worksB' newer | worksB' not contained in B: newer | decided | forbidden by policy. If it happens, rewritten commits count as new. A common ancestor is expected |
| [M9](#case-M9) | worksC > A | worksC > A | worksC > A | worksC newer | covered | — |
| [M10](#case-M10) | worksM2 > M1 > A | workssame | workssame | workssame | covered | — |
| [P1](#case-P1) | worksP2 > P1 | n/anot on the branch | worksP2 newer | worksP2 newer | decided | latest push wins. Atmos Pro cancels P1's set |
| [P2](#case-P2) | breaksP1' and P1 unrelated | n/anot on the branch | worksP1' newer | worksP1' newer | decided | latest push wins |
| [P3](#case-P3) | breaksP and B unrelated: stuck | n/anot on the branch | n/asays nothing about B | worksP not contained in B: planned | decided | plan against `actual`. Affected stacks from the diff against the pull request's base |
| [P4](#case-P4) | worksP2 > B | n/anot on the branch | worksP2 newer | worksP2 newer | covered | — |
| [P5](#case-P5) | worksQ > A | n/anot on the branch | worksQ newer | worksQ newer | decided | plan against `actual`. Affected stacks from the diff against the parent pull request |
| [P6](#case-P6) | n/a— | n/a— | n/a— | n/a— | split | see P7 to P11 |

### Decided: the order

`k > c`, "k is newer than c", when `k ≠ c` and `k` is not in `c`'s history. `c`'s history is every ancestor of `c`, plus every commit of a merged pull request whose merge commit is `c` or one of its ancestors. `k = c` is the same sha: planned again (P11, drift). `k < c` is defined as not (`k > c` or `k = c`): `k` is in `c`'s history. Slide 3's guards use exactly these. Then `drop` and `start_plan` always cover every commit, so nothing is stuck. It matches every decision above. A rewritten commit is new (M8). Atmos Pro plans a pull request behind the default branch (P3). Atmos Pro drops a late event once it applies a newer commit (M5). Atmos Pro ignores a reset back to an older commit (M7, and rollback is question 4). The pull request lookup covers squash and rebase merges (P8, P9).

### Pull request commits can be applied

The latest push wins and a newer push cancels. Plans run against `actual`, and which stacks are affected comes from the diff against the pull request's base or parent pull request. Atmos Pro applies a pull request commit in a preview environment, or when the merge event maps to `apply` and continues the set (P10). So a pull request commit can become `actual`, and the order between it and the default branch matters both ways (P7 to P9).

### Affected is diffed against the base, plans against `actual`

Decided: the Atmos CLI sets the base. A push diffs against the commit before the push (a forced push against `HEAD~1`). A pull request diffs against its base (for a stacked pull request, that is its parent). A release diffs against the latest release Atmos Pro recorded (tasks C6, P15). Plans compare with `actual`, the last applied commit per component. Accepted: if B changes component X but B's set is never applied, C's diff misses X. Then X stays behind the code until another commit touches it. See question 20 on slide 7.

### One push, one workflow run

Decided. GitHub runs a push workflow once per push, for its head commit. The push diffs against the commit before the push, so that one run covers every commit in it. See question 3 on slide 7.

### Rollback by reset

Future (M7). A forced push diffs against `HEAD~1`, so a reset back to A reports only A's own changes. Those changes are older than `actual`, and Atmos Pro drops them and reverts nothing. A revert commit works. How rollback should work is question 4 on slide 7.

### When Atmos Pro checks the order

Moved to slide 5: Atmos Pro checks a child in transit at once. It checks a child at rest or final only when an event touches its set.

### Pull request lookup

GitHub's `GET /repos/{owner}/{repo}/commits/{sha}/pulls` returns the pull request a commit came from, also after a squash or rebase merge. Its `merge_commit_sha` is the merge commit, the squash commit, or the last rebased commit. Atmos Pro does not have to record anything in advance.

### Stale plan, and the merge

Decided: a plan is stale when `actual` moved since Atmos Pro made it, or when it is older than `plan_ttl`. `plan_ttl` is set per stack and is unlimited when omitted (question 14). Atmos Pro checks age only at approval, `noch` never goes stale, and Atmos Pro never plans an approved plan again for its age. Slide 3 now has `approve_stale`. If `actual` moves after approval, Atmos Pro resets the approval: plan again, approve again. Decided: Atmos Pro keys a change set by commit and base, so the push of M to the default branch starts its own set. Applying the same change twice is accepted, since a second apply finds nothing to do. Atmos Pro plans the equal commit again, and the plan finds nothing to do (P11).

## Open questions

collected from slides 1 to 10 · what the next part of the system has to answer · 29 questions

Every question still open in the model, in one place. Questions 1 to 7 come from slides 2 to 6. Questions 8 to 19 come from reviewing the configuration proposal on slide 8, and 20 to 26 from the walk-through. Every question is now decided, future work, or a task (24). The work they lead to is on slide 10.

| # | Question | Where | Why it matters | Status |
| --- | --- | --- | --- | --- |
| 1 | Does the merge commit join the pull request's change set, or start a second one? | slides 4, 6 | Decided: Atmos Pro keys a set by commit and base. The merged event continues the pull request's set when head and base match (P10). The push of M starts its own set. A second apply of the same change is accepted. | decided |
| 2 | Which base should `describe affected` diff against? | slide 6 | Decided: the Atmos CLI defines it. A push diffs against the commit before the push. A pull request diffs against its base. A stacked pull request's base is its parent, so there is no special case. A release diffs against the latest published release that Atmos Pro recorded, whether or not Atmos Pro applied it (tasks C6, P15). Plans still compare with `actual`. The gap this leaves is question 20. | decided |
| 3 | Do commits inside a multi-commit push need their own run? | slide 6 | Decided: no. A push diffs against the commit before the push, so one run covers every commit in it. | decided |
| 4 | Rollback. | slide 6 (M7) | To think about: how a rollback should work. For now no rollback occurs by itself: a forced push runs `push` workflows, but the Atmos CLI diffs against `HEAD~1` (`pkg/ci/providers/github/base.go`). So a reset to A reports only A's own changes, never what B changed. Those children are older than `actual`, and Atmos Pro drops them. Today's Atmos Pro does not revert B either. A revert commit works today: it diffs against the commit before the push and is newer than B. | future |
| 5 | What does "desired" mean across instances, and how does drift detection on the default branch fit in? | slide 2 | Decided: desired is the code at a commit: the set's commit for a change set, `actual` for drift detection. Drift detection plans each component individually. It runs no `describe affected`, creates no change set and has no children. Remediation applies, for that one component, the ref the detecting run used: `actual` when it ran. | decided |
| 6 | Write containment into slide 3's guards. | slides 3, 6 | Decided: slide 6 defines `>`: newer when not in `a.c`'s history. This covers ancestors and, through the GitHub API, commits of pull requests merged by squash or rebase. `<` is not (`>` or `=`). Slide 3 uses `drop [k < a.c]` and `start_plan [k ≥ a.c]`. | decided |
| 7 | How is Atmos Pro configured: predefined operations per component type, overrides through a GitHub workflow, GitHub events mapped to operation names? | slide 8 | Decided: slide 8's shape. `release.published` as today. Inputs use regular Atmos settings and metadata templating. Approval comes from GitHub environments now and from Atmos Pro later. Preview teardown is a `destroy` operation. Atmos Pro reads existing `workflows:` blocks as terraform component configs and maps them to operations by workflow name. | decided |
| 8 | Apply must use the approved plan. | slide 8, slide 3 | Decided for now: apply plans again (`atmos terraform deploy` and the other types' equivalents). A plan is not stale when `actual` is unchanged and, when the user sets `plan_ttl`, the plan is younger than it. Atmos Pro treats a plan that is not stale as consistent with what apply will do, for every component type. Plan storage and verification is question 22. | decided |
| 9 | Write the workflow input contract. | slide 8 | Decided for now: Atmos Pro dispatches with `workflow_dispatch`. Mandatory inputs are `component`, `stack` and `sha`. Everything else, such as the environment or operation name, is a custom input the user defines in the operation config, with values from Atmos templates. No built-in `trigger`, `event`, `run_id` or `base`. May be revisited later. | decided |
| 10 | Write the result contract for each operation. | slide 8, slide 1 | Decided: when Atmos runs in CI with Atmos Pro configured, the Atmos CLI uploads the metadata of every execution to Atmos Pro. Atmos Pro maps executions to workflow runs and change set children itself, through the GitHub OIDC token. The upload format, including how each component type reports no changes, changes or an error, is question 23. | decided |
| 11 | Make `apply` mean "converge". | slide 8, slide 2 | Decided: a child that `describe affected` marks `deleted: true` (`deletion_type: component \| stack`) runs its type's `destroy` where the event map says `apply`, under the same approval. Success lands in `InSync` (slide 2). Only `deleted: true` counts as removal. A disabled component (`metadata.enabled: false`, `settings.pro.enabled: false`) leaves Atmos Pro management, and its resources stay. `describe affected` omits it from the output. Needs an Atmos CLI that uploads the flag (v1.206.0 and the #2249 upload fix). Protection against an automatic destroy: question 14. | decided |
| 12 | Run a change set in dependency order. | slide 4 | Decided: order holds inside one set only, from `settings.depends_on`. Both plan and apply wait. A child starts once each dependency is `ready` (planned in a plan-only set, applied or no changes in an apply set). A child of a failed, blocked, declined or cancelled dependency is `blocked`, as Atmos Pro does today, and runs after someone retries that dependency. Destroys are children of the same set, in reverse order. The details wait for question 24. | decided |
| 13 | Record built-in PR behaviour. | slides 5, 8 | Decided: for now the `describe affected` upload is the trigger, and Atmos Pro handles whatever upload arrives. Which pull requests, bases and target branches upload is the repository's workflow configuration, not Atmos Pro's concern. A new push or a new base (`edited`) uploads, and the upload cancels the pull request's earlier open sets. Its upload cancels a closed, unmerged pull request or, when no upload arrives, a delayed reconcile job (Inngest) cancels it. Draft pull requests keep today's hold. Atmos Pro handling GitHub events itself is question 25. | decided |
| 14 | Policy defaults and `destroy`. | slide 8 | Decided. Approval is a GitHub environment protection rule, as today. Atmos Pro waits while GitHub holds the run. With no rule, the change is approved at once. There is no Atmos Pro `approval` setting for now. Apply always re-plans, since there is no plan storage yet (question 22). A plan older than `plan_ttl` is never approved: `approve_stale` re-plans it. An omitted `plan_ttl` means no limit. `policy.destroy` is `true` or `false`, default `false`: with `false` Atmos Pro only plans a destroy, and the child rests in `changes`. It covers converge destroys and events mapped to `destroy`. `metadata.locked` stays as a per-component guard. How users configure it is their choice, so a destroy never stalls a merge queue by default. | decided |
| 15 | More than one workflow per event. | slide 8 | Out of scope for now. Today `workflows:` is a map, so one event can also run tests, scans or cost estimation. The new map runs one operation per event. Ideas for later: a list of operations per event, or custom operations that do not change state. | future |
| 16 | Manual runs. | slide 8, question 4 | Decided: nobody triggers workflows by hand. Only Atmos Pro dispatches the plan, apply and destroy workflows, from an upload. The event map has no `workflow_dispatch` key. The manual dispatch in the ECS example's `release.yaml` is wrong and does not shape the config. An out-of-band change is a commit. A rollback is a revert commit until a rollback design exists (question 4). | decided |
| 17 | Drift schedule and inventory upload. | slides 3, 5, 8 | Decided: the schedule stays in the Atmos Pro dashboard (cron, timezone, concurrency, on/off), and "run drift now" in the toolbar stays. `policy.drift_detection` only enables drift per stack. The inventory is a second kind of upload: no change set. The Atmos CLI deprecates `--upload`:`atmos list instances` uploads by itself in CI with Atmos Pro configured (question 10). `actual` has no token until `initial_commit`, and `c` is null until the first apply. `drift` runs only when `actual` has a commit. The inventory gives deployed instances their starting `actual` at onboarding only, as initial marking: no inventory transition. `Verify drift after apply` stays as today: `apply_ok` fires `drift`. | decided |
| 18 | Which results fail the PR or queue check? | slide 4 | Decided: built in, no config, keeping today's behaviour. One "Atmos Pro" check per set: `action_required` when held, `in_progress`, `timed_out` when reconciled. `NoChanges`, `HasChanges`, `Applied` succeed. `Failed`, `PartiallyFailed` (blocked children included), `Declined`, `NotApplied`, `PartiallyApplied` fail. New: `Superseded` is `neutral`, `Cancelled` is `cancelled`. Drift has no set and never touches a check. `fail_on_drift` is not in today's docs, and Atmos Pro drops it. | decided |
| 19 | Promotion between environments. | slides 4, 8 | Decided: one `describe affected` run reports every affected instance in every stack, so staging and prod changes are always children of the same set. Promotion is dependency order (question 12): prod declares `depends_on` on the staging instance, waits until staging is `ready`, and is `blocked` if staging fails. No cross-set guard. | decided |
| 20 | Components left behind by an unapplied change. | slide 6 | Decided: accepted. Case: a reviewer declined X's change in B, or it failed and nobody retried it. If C changes only Y, X stays behind the code until a commit touches X again. Drift detection plans `actual`, so it does not report this. | decided |
| 21 | Preview environments as a first-class concept. | slide 8 | To brainstorm: preview environments as their own concept in Atmos Pro, not only a stack whose event map applies pull request heads. For now, accepted: only a `destroy` operation destroys a preview (`closed: destroy`, `merged: destroy`). Atmos Pro never dispatches a preview disabled by removing its label, so the preview stays deployed until then. | future |
| 22 | Plan storage and verification. | slide 3 | Hand the approved plan to apply, or check that apply runs the same plan. How: plan files keyed by commit, `actual` and component instance, or a digest check for types without plan files. A separate feature. When it comes, revisit question 29: a merged event that starts a new set cannot use the plan approved in the pull request's set. | future |
| 23 | Execution upload format. | slides 9, 10 | Decided: the Atmos CLI's existing execution record, an envelope plus a versioned extension per command, interpreted by Atmos Pro. Slide 9 maps it to slides 1 to 5. The two gaps need CLI changes:`base_sha` in the `describe affected` extension (task C1) and the terraform extension for `destroy` (task C2). | decided |
| 24 | Task: test how `describe affected` reports instances marked `deleted`. | slides 4, 7 | Run experiments, each with and without `--upload`, and record the output. Test these cases. A component removed from a stack. A whole stack file removed. A stack or component renamed. An instance moved to another stack. A component made abstract. An import removed. `metadata.enabled: false` and `settings.pro.enabled: false`. A parent removed while its child changes. A child removed while its parent changes. Removed then restored in the same pull request. A locked component. Push, pull request, merge queue and release bases. For each case: does the Atmos CLI report it, and with which `deletion_type`? Does an instance marked `deleted` keep its `depends_on` so Atmos Pro can build the reverse order (questions 11 and 12)? | task |
| 25 | Atmos Pro handles GitHub events itself. | slide 5 | Today the `describe affected` upload is the trigger, and the workflow decides which events and branches upload. Later Atmos Pro could act on the webhooks it already receives. Examples: cancelling on `closed` or `edited` without an upload, or guarding apply on a non-default base. This must stay backward compatible with upload-driven repositories. | future |
| 26 | Is a plan-only dependency ready with changes? | slide 4, question 19 | Decided: yes, as today. A plan-only dependency is `ready` once planned, whatever the plan found. On a release, prod's apply waits only for staging's plan to finish. Promotion means "staging's plan ran first", not "staging applied it". | decided |
| 27 | Dependency order inside slide 3. | slides 3, 4 | For now the change set holds a child until its dependencies are `ready`. Slide 3's `commit` fires only then, so slide 3 stays about one component. Later: model the dependency condition and `blocked` in the per-component net itself, as a guard on `start_plan` that reads other components' places. | future |
| 28 | Is a push a trigger? | slides 4, 5, 8 | Decided: yes. `push` becomes an event key, so a push to the default branch can plan or apply without a pull request. Today the CLI refuses push and release uploads when it detects the event (task C7). Atmos Pro creates push and release sets and puts their check on the commit itself (task P16). | decided |
| 29 | Is a pull request set keyed by the head alone? | slides 4, 6 | Decided: no, accepted as it is. With the default checkout, a pull request run uses the tip of `main` at that run as its base. The merged event uses the tip of `main` just before the merge. If `main` moved between the two, the merged event starts a new set, and P10 does not apply. The merged upload does not cancel the earlier set, which stays `HasChanges`. The infrastructure result is the same, because apply plans again either way. Only the history shows two sets for one pull request. Revisit this case with plan storage (question 22): then the approved plan, and the set it belongs to, matter. | decided |

### How they connect

Questions 1, 2, 3 and 7 are all about the part of the system that makes change sets from GitHub events. They ask which events start a run, which commit and base a run uses, and how Atmos Pro groups runs into sets. Question 5 is about what "desired" means for a component, and question 4 about returning it to an earlier state (rollback). Question 6 fixes the commit order slide 3's guards use. Questions 8 to 10 and 23 are the contracts between Atmos Pro and the workflows it dispatches. Questions 11 to 19 and 26 are behaviour the configuration did not express yet.

## Configuration: a proposal

v1 · events map to operations · from the two example repos and the current `settings.pro` docs

Today every stack wires GitHub webhook activities straight to workflow files: `pull_request.opened → atmos-terraform-plan.yaml` and so on. That one map carries four different decisions at once. Atmos Pro can see none of them. The four decisions are: what an operation does, which ref an environment should follow, which gates an apply passes, and what a run diffs against. The proposal keeps the event map but makes its values operations, defined per component type. This lets configuration drive the state machines on slides 1 to 4.

### What the example configs really say

| Config | Events wired today | What it means |
| --- | --- | --- |
| advanced · `mixins/atmos-pro/default.yaml` | PR opened / synchronize / reopened → plan. PR merged → apply. Release released → apply. Drift detect → plan with upload, remediate → apply | every environment follows the default branch, and also applies again on every release |
| ECS · `dev.yaml` | PR activities → plan. Merge queue → apply. Drift on | dev follows the merge queue: Atmos Pro applies it before the commit lands on `main`, and a failed apply rejects the PR |
| ECS · `prod.yaml` | PR activities and merge queue → plan. Release released → apply. Drift on with remediate → apply | prod follows releases. Everything else is visibility |
| ECS · `preview.yaml` | PR opened / synchronize / reopened / labeled → apply. Merged / unlabeled → destroy. Drift off | preview follows the PR head while the `deploy` label is present. Atmos Pro destroys it when the PR ends. The label check itself is in the GitHub workflow |

### What gets in the way

### Atmos Pro cannot tell plan from apply

Workflow filenames are arbitrary, and the docs say so. Because it does not know which operation ran, Atmos Pro cannot move slide 1's component state or slide 3's tokens. It also cannot enforce "apply only after approval". It needs workarounds: for example, the merge queue uses `synchronize` as a fallback.

### The intent is spread

Nothing records "Prod follows releases". It comes from which events refer to the apply workflow. The rest is in GitHub workflows. They hold the `no-apply` and `deploy` label checks, and the base that `describe affected` uses (PR base, merge-group base, previous tag). The GitHub environment hides the approval gate.

### GitHub vocabulary in every stack

Each stack lists `opened`, `synchronize`, `reopened`, `labeled`, `unlabeled` with the same workflow, repeated through YAML anchors in each file. Every stack repeats the inputs `component`, `stack` and `sha`, although every dispatch needs them.

### The proposal: events map to operations

Keep the event map people already know, but its values name an operation instead of a workflow. `atmos.yaml` defines how an operation runs, once per component type. Atmos Pro then knows what every dispatch does, and can drive the state machines, approvals and stale plans from it.

| Part | Where | Answers |
| --- | --- | --- |
| `operations` | `atmos.yaml`, per component type. A component may override one operation in its own stack config | how `plan`, `apply` and `destroy` run: workflow and extra inputs |
| event map: `pull_request`, `merge_group`, `release`, `push` | stacks, per environment | which operation each GitHub event runs: `plan`, `apply`, `destroy` or `none` |
| `policy` | stacks | plan freshness (`plan_ttl`), whether destroys run (`destroy`, default `false`) and whether drift detection runs. Approval is not here: it comes from GitHub environment protection rules |

#### atmos.yaml · operations per component type

```
components:
  terraform:
    pro:
      operations:
        plan:
          workflow: atmos-terraform-plan.yaml
          inputs:
            runner: "{{ .settings.gh_runner }}"
        apply:
          workflow: atmos-terraform-apply.yaml
          inputs:
            github_environment: "{{ .vars.tenant }}-{{ .vars.stage }}"
        destroy:
          workflow: atmos-terraform-destroy.yaml
  helmfile:
    pro:
      operations:
        plan:    { workflow: atmos-helmfile-diff.yaml }
        apply:   { workflow: atmos-helmfile-apply.yaml }
        destroy: { workflow: atmos-helmfile-destroy.yaml }
# component, stack, sha and the run id are always passed
```

#### Default branch · advanced example

```
settings:
  pro:
    enabled: true
    pull_request:
      opened: plan
      synchronize: plan
      reopened: plan
      merged: apply
    policy:
      plan_ttl: 30m
      drift_detection: true
```

#### Dev · applied in the merge queue

```
settings:
  pro:
    enabled: true
    pull_request:
      opened: plan
      synchronize: plan
      reopened: plan
      labeled: plan
      unlabeled: plan
      merged: plan      # already applied
    merge_group:
      checks_requested: apply
    policy:
      drift_detection: true
```

#### Prod · applied on release

```
settings:
  pro:
    enabled: true
    pull_request:
      opened: plan
      synchronize: plan
      reopened: plan
      labeled: plan
      unlabeled: plan
    merge_group:
      checks_requested: plan
    release:
      published: apply
    policy:
      plan_ttl: 30m
      drift_detection: true
```

#### Preview · follows the PR while labeled

```
settings:
  pro:
    # existing Atmos function: live PR labels
    enabled: !ci.labels [deploy]
    pull_request:
      opened: apply
      synchronize: apply
      reopened: apply
      labeled: apply
      merged: destroy
      closed: destroy   # missing today
      # label removed: the instance is disabled and stays up
      # until the PR is closed or merged (question 21)
    policy:
      destroy: true     # teardown on closed / merged
      drift_detection: false
```

#### One component · a different apply

```
components:
  terraform:
    ecs-service:
      settings:
        pro:
          operations:
            apply:
              workflow: atmos-ecs-deploy.yaml
```

### Rules

### One apply source per environment

The event mapped to `apply` defines which commits an environment applies: the PR head, the queue commit, the default branch or the release. Drift detection does not use it. It plans each instance's `actual` commit (question 5). `atmos validate` rejects two apply sources, such as the advanced example's `merged` and `release`. A stack can map destroy and plan freely.

### `push` is an event key

Decided. `push: apply` (or `plan`) makes a push a trigger, for repositories that change the default branch without a pull request flow. A push has no activity types, so the key has no sub-keys. The workflow's `on: push: branches` sets which branches push. Atmos Pro keys the set by the pushed head and the commit before the push (a forced push: `HEAD~1`). Its check goes on the pushed commit. A push counts as an apply source, so a stack cannot map both `push` and `pull_request.merged` to `apply`. No preset maps it.

### Values are operation names

A value is an operation name: `plan`, `apply`, `destroy` or `none`. There are no conditions in the map. An omitted event does nothing. Every key is a GitHub activity name, spelled in full: no aliases, so the map reads exactly like the webhook. One exception, decided: `closed` means closed without merging, and a merged close matches only `merged`. The two never overlap. Mapping both means "whenever the pull request ends".

### Destroy is protected

Decided (question 14). `policy.destroy` is `true` or `false`, and the default is always `false`. It covers every destroy: a converge destroy of an instance marked `deleted` and an event mapped to `destroy`. With `false`, Atmos Pro plans the destroy and the child rests in `changes`, so the pending destroy stays visible. With `true`, the destroy runs like any apply, through the same GitHub environment approval. A component with `metadata.locked: true` is a second, per-component guard. A preview stack sets `destroy: true`. How users configure it is their choice.

### Approval comes from GitHub, as today

Approval is a GitHub environment protection rule. When GitHub holds the deployment for a reviewer, Atmos Pro waits. When the environment has no rule, nothing holds the run, so the change is approved at once. The same applies to a destroy. Atmos Pro approvals are future work (question 7). Apply always re-plans until plan storage exists (question 22). A plan older than `plan_ttl` is never approved. An omitted `plan_ttl` means no limit, as today.

### Drift detection is a policy switch

`policy.drift_detection: true` plans each instance at its `actual` commit on a schedule. It runs no `describe affected` and creates no change set. When drift detection finds drift, the fix applies that same ref through the same GitHub environment. With a protection rule it waits for a reviewer. Without one it runs at once. There is no separate remediate switch. The workflows come from the component type's `plan` and `apply`.

### Labels use what Atmos already has

An opt-in label gates a component through `settings.pro.enabled: !ci.labels [deploy]`: without the label the component is simply not in the change set. A repo-wide label such as `no-apply` stays in the GitHub workflow, which decides whether to call Atmos Pro at all. Atmos Pro's config stays free of GitHub conditions.

### Preview teardown is a `destroy`

Decided for now: a `destroy` operation destroys a preview. It runs from an event mapped to it, such as `closed: destroy`. Removing the `deploy` label disables the component, so Atmos Pro never dispatches it and does not destroy it. A dedicated preview mechanism is future work: question 21 on slide 7.

### Operations resolve through the type

An operation name resolves to the component's override if it has one, otherwise to its type's definition in `atmos.yaml`. Event maps never name workflow files.

### How it answers the open questions (slide 7)

### 1 · Atmos Pro keys sets by commit and base

Decided. The merged event continues the PR's set when it carries the same head and base. The push of the merge commit starts its own set. Atmos Pro accepts a second apply of the same change.

### 2 · The base comes from the Atmos CLI

Decided. A push diffs against the commit before the push, and a PR against its base. A release diffs against the latest release Atmos Pro recorded (tasks C6, P15). The base only decides which components join a set. Plans compare with `actual`.

### 3 · One event per PR, merge or release

Mapped events are PR, queue, merge and release events, never single commits, so a multi-commit push needs no run per commit. Containment already covers the commits in between.

### 5 · "Desired" is the code at a commit

Decided: for a change set, it is the set's commit. For drift detection, it is the instance's `actual` commit when the run starts. Remediation applies that ref. Rollback is future work (question 4): under the decided commit order, Atmos Pro drops an older commit, such as a republished older release, as superseded.

### 7 · This slide

Operations per component type in `atmos.yaml`, overridable per component. Stacks map GitHub events to operation names, written out in full.

### Preview applies pull request commits

Decided. Apply happens wherever the event map says `apply`: the default branch, a merge queue, a release, or a PR head for a preview. Commit order inside a preview is "latest push wins".

### Review: missing pieces

Plan handoff to apply, the workflow input and result contracts, and several workflows per event (later). Slide 7 lists them as questions 8 to 19. The former blockers 8 to 10 are decided for now. Questions 11 to 14, 16 to 19 and 23 are decided.

### Decided details

The release event is `release.published`, as today. Values in `atmos.yaml` inputs use regular Atmos settings and metadata templating, resolved per component instance. Approval supports both sources: GitHub environments now, an Atmos Pro approval later. Atmos Pro reads existing `workflows:` blocks as terraform component configs: each workflow becomes `plan`, `apply`, `destroy` or drift by its workflow name. `apply` converges: an instance `describe affected` marks `deleted: true` runs `destroy` instead. Disabling a component only stops Atmos Pro managing it. Atmos Pro destroys nothing.

## Execution upload

v1 · from the Atmos CLI code (`cloudposse/atmos` main, 263b5ed) · question 23

Every Atmos command run in CI with Atmos Pro configured reports one execution record to `POST /v1/atmos/exec`. Reporting needs no flag: the gate is "running in a recognized CI and Atmos Pro has credentials" (`pkg/proexec/gate.go`). The record is a fixed envelope (`ExecUploadRequest`, `pkg/pro/dtos/exec.go`) plus a `data` extension specific to the command, each with its own `version`. The CLI sends raw results. Atmos Pro interprets them. This slide maps those records onto slides 1 to 5.

### The envelope: every command

| Field | What it holds | Used by the model for |
| --- | --- | --- |
| `execution_id` | a new UUID per invocation. It also keys an out-of-band `data` blob | idempotency of one result |
| `atmos_pro_run_id` | from `ATMOS_PRO_RUN_ID`, set in CI. It correlates every record of one run | finding the child that Atmos Pro dispatched the run for (question 10) |
| `command`, `args`, `flags` | the Cobra command path, positional arguments and flags, kept apart and masked | which slide 3 transition the result fires. It overrides the filename guess |
| `exit_code` | the command's exit code | the result, with the per-command rules below |
| `git_sha` | the checked-out commit, always the local `HEAD`. On pull request events, it is usually GitHub's test merge | content only. The commit `k` is the pull request head on pull request events (task C1) |
| `repo_url`, `repo_name`, `repo_owner`, `repo_host` | the repository, with credentials stripped from the URL | the workspace and repository |
| `atmos_version`, `atmos_os`, `atmos_arch` | the CLI build | which `data` features to expect (for example the `deleted` flag, question 11) |
| `metrics` | wall time, CPU time, memory and I/O of the whole command | nothing yet |
| `data` | the command's extension, inline, or a blob URL from `POST /v1/atmos/exec/data` when the record is too large. It is never chunked | see the next table |

### Extensions per command

| Command | Delivery | `data` | Moment on slide 5 |
| --- | --- | --- | --- |
| `atmos describe affected` | sync | `{version: 1, stacks: [...]}`: the affected instances, including `deleted` and `deletion_type` | GitHub event with an affected upload: create or continue the set |
| `atmos terraform plan` | sync. The CLI adds `-detailed-exitcode` automatically when the gate is open | `{version: 1, components: [...]}`, one entry per component, also for a single one. Each entry has: `component`, `stack`, `exit_code`, `has_changes`, `has_errors`, `errors`, `warnings`, `resource_counts` (create, change, replace, destroy), `changes`, `outputs` (sensitive masked), `logs` (masked, base64) | Run reports its result |
| `atmos terraform apply`, `deploy` | sync. `deploy` counts as `apply` |  |  |
| `atmos list instances` | async | `{version: 1, instances: [...]}`, attached with or without `--upload` | Inventory upload |
| any other command, including `terraform destroy` | async | none: envelope only | — |

### From a result to the state machines

| Record | Result | Slide 1 component | Slide 3 transition |
| --- | --- | --- | --- |
| `terraform plan` | `exit_code` 0 | `InSync` | `plan_noch`. For an instance marked `deleted`, `remove_noch [d]` then records the removal |
| `exit_code` 2, `has_changes` | `OutOfSync` | `plan_ch` |  |
| anything else, `has_errors` | `Failed` | `plan_err` |  |
| `terraform apply`, `deploy` | `exit_code` 0 | `InSync` | `apply_ok [not d]` |
| anything else | `Failed` | `apply_err` |  |
| `terraform destroy` | `exit_code` 0 | `InSync` for an instance marked `deleted` (slide 2). `OutOfSync` otherwise (slide 1) | `apply_ok_destroy [d]` for an instance marked `deleted`: the instance moves to `instance_pool`. `apply_ok [not d]` otherwise |
| anything else | `Failed` | `apply_err` |  |
| a plan for drift | as for `plan` | as for `plan` | the result of the plan that `drift` started. Atmos Pro knows it dispatched a drift run. The record does not say so |

Other component types (helmfile, packer and so on) map their own exit codes to the same results, declared with their operations in `atmos.yaml` (slide 8). Atmos Pro measures the plan's age for `plan_ttl` from when it receives the record. Plan uploads are synchronous, so that is when the plan ended.

### Notes

### Uploading needs no flag

The code already does what questions 17 and 23 decided. The CLI sends records whenever the gate is open. `describe affected` and `list instances` attach their data without `--upload`. `--upload` and `--upload-status` remain as the older, separate upload paths and can be deprecated.

### Sync where the model waits

Plan, apply, deploy and describe affected block until their record arrives, with a configurable timeout, because a set or a transition waits on them. Everything else is fire-and-forget.

### Required: the base of a set (task C1)

Commit and base identify a set (slide 4). The record carries `git_sha`, the head, but the `describe affected` extension has only `stacks`: Atmos logs the base it auto-detected and does not send it. The older `/affected-stacks` upload has `head_sha` and `base_sha`. The extension needs `base_sha` too.

### Required: destroy has no extension (task C2)

`terraform destroy` reports only the envelope. So a converge destroy (question 11) has an exit code but no component, stack or resource counts in `data`. Atmos Pro has to read the instance from `args` and `flags`. Covering `destroy` with the terraform extension closes this.

## Implementation tasks

v1 · what the decisions on slides 1 to 9 require · 26 tasks

Every decision recorded so far, turned into work. Each task names who builds it and the slide or question it comes from. The end of this slide lists the open questions that still block design. They are not tasks yet.

| # | Where | Task | From |
| --- | --- | --- | --- |
| C1 | Atmos CLI | **Send the base with `describe affected`** Add `base_sha` and `head_sha` to the execution record's `describe affected` extension. Increase its `version` to 2. `head_sha` uses the same rule as the older `/affected-stacks` upload. On pull request events, it is the pull request head from the event payload. On other events, it is the checked-out commit. Today the Atmos CLI only logs the base, and `git_sha` is always the local `HEAD`. On pull request events, that is the test merge. | slide 9 · questions 2, 23 |
| C2 | Atmos CLI | **Cover `terraform destroy`** Add `destroy` to the terraform extension, so its record carries `component`, `stack`, `exit_code`, `resource_counts` and `errors` like plan and apply. Send it synchronously, like apply. | slide 9 · questions 11, 23 |
| C3 | Atmos CLI | **Keep the `deleted` flag in every upload** Make sure `deleted` and `deletion_type` reach Atmos Pro in the execution record, not only in the older upload (the #2249 bug). State the minimum Atmos version for converge. | slide 7 · question 11 |
| C4 | Atmos CLI | **Deprecate the upload flags** Deprecate `--upload` on `describe affected` and `list instances`, and `--upload-status` on plan and deploy. The execution record already uploads whenever Atmos runs in CI with Atmos Pro configured. Retire the older upload paths once Atmos Pro reads only execution records. | slide 9 · questions 17, 23 |
| C5 | Atmos CLI | **Configuration schema** `atmos.yaml`: operations (`plan`, `apply`, `destroy`) per component type. Each operation has a workflow, custom inputs and, for types other than terraform, an exit-code mapping. Overrides per component. Stacks: the event map with operation names, including `push`, and `policy`. The policy has `plan_ttl` (default no limit), `destroy` (`true` \| `false`, default `false`) and `drift_detection`. No `approval` key: approval comes from GitHub environments. `atmos validate` rejects two apply sources. | slide 8 · questions 7, 9, 14, 23 |
| C6 | Atmos CLI | **Base for a release** Add a `release` case to `ResolveBase` (`pkg/ci/providers/github/base.go`). Today a release gets the fallback base `refs/remotes/origin/HEAD`, so a release cut from the tip of `main` diffs to nothing. With Atmos Pro configured, the base is the latest release Atmos Pro recorded for the repository (P15). If Atmos Pro is not configured, the base is the previous published release from the GitHub API. | slide 6 · question 2 |
| C7 | Atmos CLI | **Accept push and release uploads** The older `--upload` refuses every event except `pull_request`, `pull_request_target` and `merge_group` when it detects the event ("cannot be correlated to an Atmos Pro check run"). Accept `push` (base: the commit before the push, `HEAD~1` when forced) and `release` (base: C6). The execution record already has no such limit. | slides 5, 8 · questions 2, 13, 28 |
| P1 | Atmos Pro | **Change set as an entity** Store change sets keyed by (commit, base). A later upload with the same pair continues the set (P10). A new commit or base starts a new one. No dedupe across sets. | slide 4 · questions 1, 2 |
| P2 | Atmos Pro | **Child state machine** Implement slide 3 per component instance. `actual` = (commit, epoch), with a token only while the component exists: `initial_commit` creates it with a null commit, and `apply_ok_destroy` removes it. The instance name moves between `instance_pool` and `instance`. `instance_pool` keeps the removal commit, and `drop_removed` ends older changes. The guards for `drop`, `start_plan`, resets and retries compare against `actual`. Atmos Pro plans an equal commit again (P11). A plan older than `plan_ttl` is never approved, and Atmos Pro plans it again. | slides 3, 6 · questions 8, 14, 17 |
| P3 | Atmos Pro | **Commit order** Decide `k > c` by containment in the history, plus the pull request of a commit from `GET /repos/{owner}/{repo}/commits/{sha}/pulls` and its `merge_commit_sha`, for squash and rebase merges. | slide 6 · question 6 |
| P4 | Atmos Pro | **Set status and outcome** Children in transit, at rest and final. `Pending` → `InProgress` → `Completed`. The set reopens when an event moves a resting child. The outcome rule. | slide 4 |
| P5 | Atmos Pro | **Triggers** Check children in transit at once. Check resting and final children only when an event touches their set. Implement the moments on slide 5. | slide 5 |
| P6 | Atmos Pro | **Dependency order in a set** A child starts once every dependency in the set is `ready`, for plan and for apply. Keep today's `blocked` (`BLOCKED_BY_PARENT`). Atmos Pro holds the child while a dependency is failed, blocked, declined or cancelled. It releases the child on the retry of that dependency. Destroys run in reverse order. | slide 4 · questions 12, 19 |
| P7 | Atmos Pro | **Converge and destroy protection** A child with `deleted: true` runs its type's `destroy` where the map says `apply`, under the same approval. Enforce `policy.destroy`: with `false`, the default, plan only. Respect `metadata.locked`. Atmos Pro only stops managing disabled components and never destroys them. | slides 5, 8 · questions 11, 14 |
| P8 | Atmos Pro | **Approvals** GitHub environment protection rules now: wait while GitHub holds the run, and treat no rule as approved at once. Atmos Pro approvals later, behind the same approval step. | slide 8 · questions 7, 14 |
| P9 | Atmos Pro | **Pull request lifecycle** An upload for a pull request cancels its earlier open sets (new push, new base). A delayed Inngest reconcile job cancels a closed, unmerged pull request with no upload. Keep the draft hold and the circuit breakers. A merged close matches only the `merged` key, never `closed`. | slide 5 · question 13 |
| P10 | Atmos Pro | **Check conclusions** Keep today's mapping. Add `Superseded` → `neutral` and `Cancelled` → `cancelled`. | slide 4 · question 18 |
| P11 | Atmos Pro | **Drift** `drift` puts `a.c` into `pending` per component, outside any change set, only when `actual` has a commit. The inventory sets the starting `actual` of deployed instances at onboarding only. Keep the dashboard schedule, "run drift now" and `Verify drift after apply`. | slides 3, 5 · questions 5, 17 |
| P12 | Atmos Pro | **Read execution records** Map each record to its child through the GitHub OIDC token and `atmos_pro_run_id`, and interpret it with slide 9's rules. | slide 9 · questions 10, 23 |
| P13 | Atmos Pro | **Dispatch** Dispatch with `workflow_dispatch`: mandatory `component`, `stack`, `sha`, plus the custom inputs from the operation config, rendered with Atmos templates. | slide 8 · question 9 |
| P14 | Atmos Pro | **Migration** Read existing `settings.pro` `workflows:` blocks as terraform component configs, mapping each workflow to `plan`, `apply`, `destroy` or drift by its name. | slide 8 · question 7 |
| P15 | Atmos Pro | **Record the latest release** Store the latest published release per repository from `release.published` uploads, whether or not Atmos Pro applied its set. Serve it to the Atmos CLI as the base for the next release (C6). Components that a failed or declined release did not update stay behind, as accepted in question 20. | slide 6 · question 2 |
| P16 | Atmos Pro | **Push and release sets** Read the `push` event key. Create sets for push and release uploads, keyed by the pushed or tagged commit and the base. Report their "Atmos Pro" check on that commit, because there is no pull request to attach it to. | slides 4, 8 · question 28 |
| E1 | examples | **Fix the ECS example** Remove the manual `workflow_dispatch` from `release.yaml`: only Atmos Pro dispatches workflows. | question 16 |
| E2 | examples | **Update the examples to the new config** Rewrite the advanced and ECS examples with operations, the event map and `policy`. Preview stacks set `policy.destroy: true` and a `closed: destroy` mapping destroys them. | slide 8 · questions 14, 21 |
| X1 | experiment | **How `describe affected` reports instances marked `deleted`** The cases listed in question 24, with and without `--upload`. The answer shapes P6's reverse order and P7. | question 24 |

### Order

### CLI first where Atmos Pro reads data

P1 needs C1 (no base, no set key). Release sets need C6, C7 and P15. Push sets need C7 and P16. P7 needs C2 and C3. P12 needs C2 for destroy records. C4 can ship once P12 reads only execution records.

### The model before the config

P1 to P5 are the core of slides 3 to 5 and work with today's `workflows:` config through P14. C5, P13 and E2 switch to the new configuration on top.

### Still open, not tasks yet

Question 24's results. Future: questions 4 (rollback, to think about), 15, 21, 22, 25, 27.
