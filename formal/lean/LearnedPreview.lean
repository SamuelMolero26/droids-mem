set_option warningAsError true

namespace LearnedPreview

-- A lesson is a list of characters. `total` is the "(N chars total)" marker.
structure Preview (α : Type) where
  shown : List α
  total : Option Nat

def cap : Nat := 500

def preview (learned : List α) : Preview α :=
  if learned.length ≤ cap then ⟨learned, none⟩ else ⟨learned.take cap, some learned.length⟩

-- No marker means complete, and a marker means something is missing.
theorem unmarked_iff_complete (learned : List α) :
    (preview learned).total = none ↔ (preview learned).shown = learned := by
  unfold preview
  split
  · simp
  · rename_i h
    constructor
    · simp
    · intro eq
      have := congrArg List.length eq
      simp only [List.length_take] at this
      omega

theorem marker_is_real_length (learned : List α) (n : Nat)
    (h : (preview learned).total = some n) : n = learned.length := by
  unfold preview at h
  split at h <;> simp_all

theorem shown_is_prefix (learned : List α) : (preview learned).shown <+: learned := by
  unfold preview
  split
  · exact List.prefix_refl learned
  · exact List.take_prefix cap learned

private def sizes (n : Nat) :=
  let p := preview (List.replicate n ())
  (p.shown.length, p.total)

#guard sizes 499 == (499, none)
#guard sizes 500 == (500, none)
#guard sizes 501 == (500, some 501)

end LearnedPreview

-- One lesson length per argument; prints "shown:total", total 0 for no marker.
def main (args : List String) : IO Unit := do
  for arg in args do
    let some n := arg.toNat? | throw (IO.userError "invalid length")
    let p := LearnedPreview.preview (List.replicate n ())
    IO.println s!"{p.shown.length}:{p.total.getD 0}"
