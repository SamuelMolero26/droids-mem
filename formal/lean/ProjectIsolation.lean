set_option warningAsError true

namespace ProjectIsolation

-- Trusted resolution happens outside this model. A project is an opaque ID,
-- not the repository basename, a caller's task_type or a fingerprint.
abbrev Project := Nat

inductive Access where
  | missing
  | ambiguous
  | bound (project : Project)
  | discovery
  deriving DecidableEq

inductive Key where
  | lesson (id : Nat)
  | verdict (source target : Nat)
  deriving DecidableEq

structure Row where
  owner : Project
  payload : Nat
  deriving DecidableEq

-- Global keys let a bad lookup (e.g. a fingerprint collision) target a real
-- foreign row. Payloads stand for arbitrary lesson or verdict contents.
abbrev Store := Key → Option Row

structure Change where
  key : Key
  value : Option Nat  -- none deletes; the caller cannot set the owner

def read (access : Access) (db : Store) (key : Key) : Option Row :=
  match access with
  | .bound p => (db key).filter (fun row => row.owner == p)
  | .discovery => db key
  | .missing | .ambiguous => none

-- A batch describes the final values for a single transaction. On a repeated
-- key the first value wins. This is a pure candidate state, not a write.
def stage (db : Store) (p : Project) (batch : List Change) (key : Key) : Option Row :=
  match batch.find? (fun c => c.key == key) with
  | none => db key
  | some c => c.value.map (fun v => ⟨p, v⟩)

-- Check old ownership before overwriting anything. Check new verdicts against
-- the proposed state so a save can introduce a lesson and its pending pair.
def endpointsLocal (next : Store) (p : Project) (c : Change) : Bool :=
  match c.key, c.value with
  | .verdict a b, some _ =>
      (read (.bound p) next (.lesson a)).isSome &&
      (read (.bound p) next (.lesson b)).isSome
  | _, _ => true

-- None rejects the entire batch. The caller keeps the old state on rejection.
-- This checks project isolation only, not revision, kind, scope or permission
-- to retire a lesson. Operator maintenance and global retention are not modeled.
def commit (access : Access) (db : Store) (p : Project) (batch : List Change) : Option Store :=
  let next := stage db p batch
  if access = .bound p ∧ batch.all (fun c =>
      (db c.key).all (fun row => row.owner == p) && endpointsLocal next p c)
  then some next else none

variable {access : Access} {db next : Store} {p q : Project} {batch : List Change}

-- Both directions matter: rejecting every write would also preserve other projects.
theorem commit_iff :
    commit access db p batch = some next ↔
      access = .bound p ∧ next = stage db p batch ∧
      ∀ c ∈ batch, (∀ r, db c.key = some r → r.owner = p) ∧
        endpointsLocal next p c = true := by
  simp only [commit, List.all_eq_true, Bool.and_eq_true, Option.all_eq_true, beq_iff_eq]
  split
  · rename_i h
    simp only [Option.some.injEq]
    exact ⟨fun he => he ▸ ⟨h.1, rfl, h.2⟩, fun h' => h'.2.1.symm⟩
  · rename_i h
    simp only [reduceCtorEq, false_iff]
    rintro ⟨ha, rfl, hc⟩
    exact h ⟨ha, hc⟩

-- Includes missing and ambiguous bindings, a different bound project, and
-- explicit global discovery. Knowing an ID never grants write access to it.
theorem reject_unbound (h : access ≠ .bound p) : commit access db p batch = none := by
  simp [commit, h]

theorem discovery_read_only (key : Key) :
    read .discovery db key = db key ∧ commit .discovery db p batch = none :=
  ⟨rfl, reject_unbound (by simp)⟩

theorem read_local_iff (key : Key) (r : Row) :
    read (.bound p) db key = some r ↔ db key = some r ∧ r.owner = p := by
  simp [read, Option.filter_eq_some_iff]

-- A successful transaction must actually apply the selected insert, update
-- or deletion. Returning the old store on every success is not sufficient.
theorem change_applied (ok : commit access db p batch = some next)
    {key : Key} {c : Change} (found : batch.find? (fun x => x.key == key) = some c) :
    next key = c.value.map (fun v => ⟨p, v⟩) := by
  rw [(commit_iff.mp ok).2.1]
  simp [stage, found]

theorem local_endpoints (ok : commit access db p batch = some next)
    {a b value : Nat} (h : ⟨.verdict a b, some value⟩ ∈ batch) :
    (read (.bound p) next (.lesson a)).isSome = true ∧
    (read (.bound p) next (.lesson b)).isSome = true := by
  simpa [endpointsLocal] using ((commit_iff.mp ok).2.2 _ h).2

-- Compare complete views, not just rows that already existed: this also
-- forbids introducing new rows visible to another project.
theorem other_project_unchanged (ok : commit access db p batch = some next)
    (other : q ≠ p) : read (.bound q) next = read (.bound q) db := by
  obtain ⟨_, rfl, valid⟩ := commit_iff.mp ok
  funext key
  unfold read stage
  cases found : batch.find? (fun c => c.key == key) with
  | none => rfl
  | some c =>
    have same : c.key = key := by simpa using List.find?_some found
    have owned := (valid c (List.mem_of_find?_eq_some found)).1
    rw [same] at owned
    change (c.value.map (fun v => Row.mk p v)).filter _ = (db key).filter _
    cases old : db key with
    | none => cases c.value <;> simp [Option.filter, Ne.symm other]
    | some r =>
      have hp := owned r old
      cases c.value <;> simp [Option.filter, hp, Ne.symm other]

private def fixture : Store
  | .lesson 1 => some ⟨10, 1⟩
  | .lesson 2 => some ⟨20, 2⟩
  | _ => none

-- Witnesses for the mutation suite: a single foreign delete poisons a batch,
-- and even a fresh verdict slot cannot connect two different owners.
private def localEdit : List Change := [⟨.lesson 1, some 3⟩]
private def mixedOwners : List Change := localEdit ++ [⟨.lesson 2, none⟩]

private def foreignPair : List Change := [⟨.verdict 1 2, some 3⟩]

example : (commit (.bound 10) fixture 10 mixedOwners).isNone = true := by decide
example : (commit (.bound 10) fixture 10 foreignPair).isNone = true := by decide
-- A caller bound to 20 cannot claim 10, or force-update 10's ID under 20.
example : (commit (.bound 20) fixture 10 localEdit).isNone = true := by decide
example : (commit (.bound 20) fixture 20 localEdit).isNone = true := by decide

-- A new local lesson and its pending verdict can be saved together.
example : (commit (.bound 10) fixture 10 [⟨.lesson 3, some 4⟩, ⟨.verdict 1 3, some 5⟩]).map
    (fun s => (s (.lesson 3), s (.verdict 1 3))) = some (some ⟨10, 4⟩, some ⟨10, 5⟩) := by
  decide

end ProjectIsolation

open ProjectIsolation

-- Go conformance: access,claimed project,old lesson ID. A replacement
-- inserts a fresh lesson and retires the old one in one transaction.
def main (args : List String) : IO Unit := do
  for arg in args do
    let [mode, claim, old] := arg.splitOn "," | throw (IO.userError "invalid case")
    let some p := claim.toNat? | throw (IO.userError "invalid claim")
    let some id := old.toNat? | throw (IO.userError "invalid target")
    let access : Access ← match mode with
      | "missing" => pure .missing
      | "ambiguous" => pure .ambiguous
      | "discovery" => pure .discovery
      | _ =>
        let some owner := mode.toNat? | throw (IO.userError "invalid access")
        pure (.bound owner)
    let visible := (read access fixture (.lesson id)).isSome
    let batch := [Change.mk (.lesson 3) (some 3), ⟨.lesson id, none⟩]
    IO.println s!"{visible},{(commit access fixture p batch).isSome}"
