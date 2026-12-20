set_option warningAsError true

namespace Candidates

-- Similarity is shared/smaller claim, compared in exact integers. `eligible` stands for
-- the SQL filter (same project, kind and scope; not itself; not a summary).
structure Cand where
  id : Nat
  inter : Nat
  size : Nat
  eligible : Bool
  deriving DecidableEq

-- Floor of 8/20 (derived by sweep in judge.go). Deliberately no upper cutoff.
def related (c : Cand) : Bool := c.eligible && c.size != 0 && 8 * c.size ≤ 20 * c.inter

def before (a b : Cand) : Bool :=
  b.inter * a.size < a.inter * b.size ||
    (a.inter * b.size == b.inter * a.size && a.id ≤ b.id)

def select (cs : List Cand) : List Cand := ((cs.filter related).mergeSort before).take 3

-- Never fewer than what qualifies, never more than three.
theorem length_select (cs : List Cand) :
    (select cs).length = min 3 (cs.filter related).length := by
  simp [select]

theorem sound (cs : List Cand) (c : Cand) (h : c ∈ select cs) : c ∈ cs ∧ related c = true := by
  have := List.mem_of_mem_take h
  rwa [List.mem_mergeSort, List.mem_filter] at this

private def c (id inter size : Nat) : Cand := ⟨id, inter, size, true⟩
private def ids (cs : List Cand) := (select cs).map (·.id)

#guard ids [] == []
#guard ids [c 1 1 1] == [1]
#guard ids [c 1 10 11] == [1]
#guard ids [c 1 8 20, c 2 7 20, c 3 0 0] == [1]
#guard ids [c 4 1 2, c 2 1 1, c 3 2 4, c 1 3 4] == [2, 1, 3]
#guard ids [⟨1, 1, 1, false⟩, c 2 1 2] == [2]

end Candidates

-- One argument per case: "id:inter:union:eligible;..." (empty for no rows).
def main (args : List String) : IO Unit := do
  for arg in args do
    let mut cs : List Candidates.Cand := []
    for row in (arg.splitOn ";").filter (· != "") do
      let [i, n, d, e] := row.splitOn ":" | throw (IO.userError "invalid row")
      let (some i, some n, some d) := (i.toNat?, n.toNat?, d.toNat?) | throw (IO.userError "invalid number")
      cs := cs ++ [⟨i, n, d, e == "true"⟩]
    IO.println ("=" ++ ",".intercalate ((Candidates.select cs).map (toString ·.id)))
