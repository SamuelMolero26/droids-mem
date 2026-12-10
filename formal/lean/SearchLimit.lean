import Init.Omega

set_option warningAsError true

def normalizeLimit (requested : Int) : Int :=
  if requested ≤ 0 then 5
  else if requested ≤ 20 then requested
  else 20

theorem nonpositive_defaults (requested : Int) (h : requested ≤ 0) :
    normalizeLimit requested = 5 := by
  simp [normalizeLimit, h]

theorem preserves_valid_limit (requested : Int) (lo : 1 ≤ requested) (hi : requested ≤ 20) :
    normalizeLimit requested = requested := by
  simp [normalizeLimit, show ¬ requested ≤ 0 by omega, hi]

theorem caps_oversized_limit (requested : Int) (h : 20 < requested) :
    normalizeLimit requested = 20 := by
  simp [normalizeLimit, show ¬ requested ≤ 0 by omega, show ¬ requested ≤ 20 by omega]

theorem normalized_limit_is_bounded (requested : Int) :
    1 ≤ normalizeLimit requested ∧ normalizeLimit requested ≤ 20 := by
  unfold normalizeLimit
  split
  · omega
  · split <;> omega

def main (args : List String) : IO Unit := do
  for arg in args do
    let some requested := arg.toInt? | throw (IO.userError s!"invalid limit: {arg}")
    IO.println (normalizeLimit requested)
