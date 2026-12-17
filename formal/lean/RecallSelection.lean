import Init.Omega

set_option warningAsError true

-- Normal hook recall, in search order. Eligibility includes the evidence gate
-- and session exclusions. Magnitudes are -BM25 in a common exact unit.
structure Candidate where
  id : Nat
  magnitude : Nat
  eligible : Bool

def meetsRate (first x : Candidate) : Bool :=
  decide (3 * first.magnitude ≤ 4 * x.magnitude)

def selectRecall (xs : List Candidate) : List Candidate :=
  match xs.filter Candidate.eligible with
  | [] => []
  | first :: rest => first :: (rest.filter (meetsRate first)).take 2

theorem no_eligible (xs : List Candidate) (h : xs.filter Candidate.eligible = []) :
    selectRecall xs = [] := by
  simp [selectRecall, h]

theorem selection_bounded (xs : List Candidate) : (selectRecall xs).length ≤ 3 := by
  unfold selectRecall
  split <;> simp <;> omega

theorem selection_ordered (xs : List Candidate) : (selectRecall xs).Sublist xs := by
  have h : (xs.filter Candidate.eligible).Sublist xs := List.filter_sublist
  apply List.Sublist.trans _ h
  unfold selectRecall
  cases xs.filter Candidate.eligible with
  | nil => exact List.Sublist.refl _
  | cons first rest =>
    exact List.Sublist.cons₂ first ((List.take_sublist 2 _).trans List.filter_sublist)

-- Even when later scores are larger, the first eligible hit sets the cutoff.
theorem selection_prefix (xs : List Candidate) (first : Candidate) (rest : List Candidate)
    (h : xs.filter Candidate.eligible = first :: rest) :
    selectRecall xs = (xs.filter fun x => meetsRate first x && x.eligible).take 3 := by
  have self : meetsRate first first = true := by simp [meetsRate]; omega
  rw [← List.filter_filter, h]
  simp [selectRecall, h, List.filter_cons, self]

theorem selection_sound (xs : List Candidate) (first x : Candidate) (rest : List Candidate)
    (h : xs.filter Candidate.eligible = first :: rest) (hx : x ∈ selectRecall xs) :
    x.eligible = true ∧ 3 * first.magnitude ≤ 4 * x.magnitude := by
  rw [selection_prefix xs first rest h] at hx
  have pass := (List.mem_filter.mp (List.mem_of_mem_take hx)).2
  simpa [meetsRate, and_comm] using pass

theorem selection_complete (xs : List Candidate) (first : Candidate) (rest : List Candidate)
    (h : xs.filter Candidate.eligible = first :: rest)
    (fits : (xs.filter fun x => meetsRate first x && x.eligible).length ≤ 3) :
    selectRecall xs = xs.filter fun x => meetsRate first x && x.eligible := by
  rw [selection_prefix xs first rest h, List.take_of_length_le fits]

-- Each argument is a semicolon-separated list of magnitude,flag pairs.
-- Return input positions so ties and the empty selection are unambiguous.
def main (args : List String) : IO Unit := do
  for arg in args do
    let rows := if arg.isEmpty then [] else arg.splitOn ";"
    let xs ← rows.zipIdx.mapM fun (row, id) => do
      let [m, flag] := row.splitOn "," | throw (IO.userError s!"invalid row: {row}")
      let some n := m.toNat? | throw (IO.userError s!"invalid magnitude: {m}")
      unless flag == "0" || flag == "1" do throw (IO.userError s!"invalid flag: {flag}")
      pure (⟨id, n, flag == "1"⟩ : Candidate)
    let ids := (selectRecall xs).map fun x => toString x.id
    IO.println ("[" ++ String.intercalate "," ids ++ "]")
