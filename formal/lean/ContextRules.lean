set_option warningAsError true

namespace ContextRules

inductive Mode where
  | orient | deep | refresh
  deriving DecidableEq

-- What mem_context says about a project's user rules when the byte budget is
-- not reached: rules in the main tier, title-only rules, and the omitted count.
structure Tier where
  main : Nat
  titles : Nat
  omitted : Nat
  deriving DecidableEq

def newest : Nat := 5
def titleCap : Nat := 10

def rules (mode : Mode) (total : Nat) : Tier :=
  let main := match mode with
    | .deep => min total (newest + titleCap)
    | _ => min total newest
  let titles := match mode with
    | .orient => min (total - main) titleCap
    | _ => 0
  ⟨main, titles, total - main - titles⟩

-- Every rule is either listed or counted as omitted, in every mode.
theorem accounted (mode : Mode) (total : Nat) :
    (rules mode total).main + (rules mode total).titles + (rules mode total).omitted = total := by
  cases mode <;> simp only [rules, newest, titleCap] <;> omega

theorem hidden_is_reported (mode : Mode) (total : Nat)
    (h : (rules mode total).main + (rules mode total).titles < total) :
    0 < (rules mode total).omitted := by
  have := accounted mode total
  omega

-- No number of rules can crowd out the other lessons.
theorem bounded (mode : Mode) (total : Nat) :
    (rules mode total).main + (rules mode total).titles ≤ newest + titleCap := by
  cases mode <;> simp only [rules, newest, titleCap] <;> omega

theorem refresh_has_no_titles (total : Nat) : (rules .refresh total).titles = 0 := rfl

#guard rules .orient 40 == ⟨5, 10, 25⟩
#guard rules .deep 40 == ⟨15, 0, 25⟩
#guard rules .refresh 5 == ⟨5, 0, 0⟩
#guard rules .refresh 40 == ⟨5, 0, 35⟩

end ContextRules

-- One "mode:total" per argument; prints "main:titles:omitted".
def main (args : List String) : IO Unit := do
  for arg in args do
    let [m, n] := arg.splitOn ":" | throw (IO.userError "invalid case")
    let some total := n.toNat? | throw (IO.userError "invalid total")
    let mode ← match m with
      | "orient" => pure ContextRules.Mode.orient
      | "deep" => pure .deep
      | "refresh" => pure .refresh
      | _ => throw (IO.userError "invalid mode")
    let t := ContextRules.rules mode total
    IO.println s!"{t.main}:{t.titles}:{t.omitted}"
