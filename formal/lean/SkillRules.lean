set_option warningAsError true

namespace SkillRules

-- A revision names one project, skill file version, assignment and rule version.
-- A new review supersedes any outstanding ticket. The store generates fresh
-- tickets and consumes each one at most once.
structure Review where
  revision : Nat
  pending : Bool
  approved : Bool

def invalidate (s : Review) : Review := ⟨s.revision + 1, false, false⟩

def judge (s : Review) (seen : Nat) (v : String) : Review :=
  if s.pending && seen == s.revision then
    ⟨s.revision, false, v == "applicable"⟩
  else s

def visible (s : Review) (sameBinding : Bool) := s.approved && sameBinding

theorem exact (s : Review) (b : Bool) :
    visible s b = true ↔ s.approved = true ∧ b = true := by simp [visible]

theorem current (n : Nat) (v : String) :
    visible (judge ⟨n, true, false⟩ n v) true = true ↔ v = "applicable" := by
  simp [visible, judge]

theorem consumed (s : Review) (h : s.pending = false) (n : Nat) (v : String) :
    judge s n v = s := by simp [judge, h]

theorem obsolete (s : Review) (seen : Nat) (v : String) (h : seen ≠ s.revision) :
    judge s seen v = s := by simp [judge, h]

theorem cannotRevive (s : Review) (v : String) :
    visible (judge (invalidate (invalidate s)) s.revision v) true = false := by
  simp [visible, judge, invalidate]

end SkillRules

open SkillRules

def main (args : List String) : IO Unit := do
  for v in args do
    let s := judge ⟨0, true, false⟩ 0 v
    IO.println s!"{visible s true}:{visible s false}:{visible (invalidate s) true}"
