import Init.Omega

set_option warningAsError true

-- Hook recall gate (recallCandidateMatch in cmd/droids-mem/session_recall.go).
-- Rates are exact fractions: 0.02 = 1/50 (rare title word), 0.20 = 1/5
-- (corroborating word). A term is "rare" when docs * 50 <= size, and
-- "supporting" when docs * 5 <= size. Go mirrors this with the exact integer
-- comparisons docs <= size/50 and docs <= size/5; the conformance test checks
-- the two agree on a grid.
structure Match where
  docs : Nat
  inTitle : Bool

def rareTitle (size : Nat) (m : Match) : Bool := m.inTitle && decide (m.docs * 50 ≤ size)
def supporting (size : Nat) (m : Match) : Bool := decide (m.docs * 5 ≤ size)
def singletonTitle (m : Match) : Bool := m.inTitle && decide (m.docs = 1)

def gate (size : Nat) (ms : List Match) : Bool :=
  ms.any (rareTitle size)
    || decide (2 ≤ (ms.filter (supporting size)).length)
    || (decide (size < 50) && ms.any singletonTitle && decide (2 ≤ ms.length))

theorem no_evidence_never_passes (size : Nat) : gate size [] = false := by
  simp [gate]

theorem rare_title_always_passes (size : Nat) (m : Match) (ms : List Match)
    (h : rareTitle size m = true) (hm : m ∈ ms) : gate size ms = true := by
  have : ms.any (rareTitle size) = true := List.any_eq_true.mpr ⟨m, hm, h⟩
  simp [gate, this]

-- A lone match outside the title is dropped: the measured what-only / tag-only loss.
theorem lone_body_match_dropped (size docs : Nat) :
    gate size [⟨docs, false⟩] = false := by
  have h := List.length_filter_le (supporting size) [(⟨docs, false⟩ : Match)]
  simp [gate, rareTitle, singletonTitle]
  simp at h
  omega

-- More evidence never revokes a pass.
theorem more_evidence_keeps_pass (size : Nat) (m : Match) (ms : List Match)
    (h : gate size ms = true) : gate size (m :: ms) = true := by
  simp only [gate, List.any_cons, List.filter_cons, Bool.or_eq_true, Bool.and_eq_true,
    decide_eq_true_eq] at h ⊢
  rcases h with (h | h) | ⟨⟨h1, h2⟩, h3⟩
  · exact Or.inl (Or.inl (Or.inr h))
  · refine Or.inl (Or.inr ?_)
    split <;> simp_all <;> omega
  · refine Or.inr ⟨⟨h1, Or.inr h2⟩, ?_⟩
    simp
    omega

def parseMatch (s : String) : Except String Match :=
  match s.splitOn "," with
  | [d, f] =>
    match d.toNat? with
    | some docs => .ok ⟨docs, f == "1"⟩
    | none => .error s!"invalid docs: {d}"
  | _ => .error s!"invalid match: {s}"

-- Argument: "size;docs,flag;docs,flag" with flag 1 for a title match.
def main (args : List String) : IO Unit := do
  for arg in args do
    match arg.splitOn ";" with
    | sizeText :: rest =>
      let some size := sizeText.toNat? | throw (IO.userError s!"invalid size: {sizeText}")
      let ms ← rest.mapM fun r => match parseMatch r with
        | .ok m => pure m
        | .error e => throw (IO.userError e)
      IO.println (gate size ms)
    | [] => throw (IO.userError "empty argument")
