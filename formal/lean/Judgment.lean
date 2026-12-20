set_option warningAsError true

namespace Judgment

inductive State | pending | compatible | conflicts
  deriving DecidableEq

inductive Verdict | compatible | conflicts | supersedes | unsure
  deriving DecidableEq

inductive Result | keep (s : State) | retire | reject
  deriving DecidableEq

def judge : State → Verdict → Bool → Result
  | s, .unsure, _ => .keep s
  | .pending, .compatible, _ => .keep .compatible
  | .compatible, .compatible, _ => .keep .compatible
  | .compatible, _, _ => .reject
  | .conflicts, .compatible, _ => .reject
  | _, .conflicts, _ => .keep .conflicts
  | _, .supersedes, confirmed => if confirmed then .retire else .reject

-- The only way to delete a lesson through a verdict.
theorem retire_iff (s : State) (v : Verdict) (c : Bool) :
    judge s v c = .retire ↔ v = .supersedes ∧ c = true ∧ s ≠ .compatible := by
  cases s <;> cases v <;> cases c <;> decide

theorem compatible_is_final (v : Verdict) (c : Bool) :
    judge .compatible v c = .keep .compatible ∨ judge .compatible v c = .reject := by
  cases v <;> cases c <;> decide

theorem unsure_changes_nothing (s : State) (c : Bool) : judge s .unsure c = .keep s := by
  cases s <;> rfl

end Judgment

-- One "state,verdict,confirmed" argument per case.
def main (args : List String) : IO Unit := do
  for arg in args do
    let [s, v, c] := arg.splitOn "," | throw (IO.userError "invalid case")
    let s : Judgment.State ← match s with
      | "pending" => pure .pending
      | "compatible" => pure .compatible
      | "conflicts" => pure .conflicts
      | _ => throw (IO.userError "invalid state")
    let v : Judgment.Verdict ← match v with
      | "compatible" => pure .compatible
      | "conflicts" => pure .conflicts
      | "supersedes" => pure .supersedes
      | "unsure" => pure .unsure
      | _ => throw (IO.userError "invalid verdict")
    IO.println (match Judgment.judge s v (c == "true") with
      | .keep .pending => "pending"
      | .keep .compatible => "compatible"
      | .keep .conflicts => "conflicts"
      | .retire => "retired"
      | .reject => "rejected")
