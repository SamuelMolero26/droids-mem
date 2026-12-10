import Init.Omega

set_option warningAsError true

-- BM25 and the overlap bonus use the same exact fixed-point units.
-- The SQLite score and Go floating-point arithmetic are outside this model.
def rerankScore (bm25 overlap : Int) : Int :=
  bm25 - overlap

theorem more_overlap_never_worsens (bm25 less more : Int) (h : less ≤ more) :
    rerankScore bm25 more ≤ rerankScore bm25 less := by
  unfold rerankScore
  omega

theorem overlap_gain_beats_bm25_gap (bm25A bm25B overlapA overlapB : Int) :
    rerankScore bm25A overlapA < rerankScore bm25B overlapB ↔
      bm25A - bm25B < overlapA - overlapB := by
  unfold rerankScore
  omega

def main (args : List String) : IO Unit := do
  for arg in args do
    let [score, overlap] := arg.splitOn "," | throw (IO.userError s!"invalid score pair: {arg}")
    let some score := score.toInt? | throw (IO.userError s!"invalid score: {score}")
    let some overlap := overlap.toInt? | throw (IO.userError s!"invalid overlap: {overlap}")
    IO.println (rerankScore score overlap)
