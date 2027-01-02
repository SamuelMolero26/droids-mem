set_option warningAsError true

namespace Retention

-- One personal session recap of a project. Lessons, rules, shared recaps and
-- other projects never enter the model. There is deliberately no field for
-- reads: how an agent consumed a recap must not decide whether it is deleted.
structure Recap where
  id : Nat
  session : Nat
  recorded : Nat
  pinned : Bool

def limit : Nat := 30

def newer (a b : Recap) : Bool :=
  b.recorded < a.recorded || (a.recorded == b.recorded && b.id < a.id)

def unpinned (rs : List Recap) : List Recap := rs.filter (!·.pinned)

-- Its session has a newer recap.
def older (rs : List Recap) (r : Recap) : Bool :=
  (unpinned rs).any fun o => o.session == r.session && newer o r

-- `o` is kept before `r`.
def before (rs : List Recap) (o r : Recap) : Bool :=
  (older rs r && !older rs o) || (older rs r == older rs o && newer o r)

def kept (rs : List Recap) (r : Recap) : Bool :=
  r.pinned || ((unpinned rs).filter (before rs · r)).length < limit

theorem pinned_kept (rs : List Recap) (r : Recap) (h : r.pinned = true) :
    kept rs r = true := by simp [kept, h]

theorem newer_irrefl (r : Recap) : newer r r = false := by simp [newer]

-- Nothing is deleted until the project is over its budget.
theorem within_budget (rs : List Recap) (r : Recap) (hr : r ∈ rs)
    (h : (unpinned rs).length ≤ limit) : kept rs r = true := by
  cases hp : r.pinned with
  | true => exact pinned_kept rs r hp
  | false =>
    have hm : r ∈ unpinned rs := by simp [unpinned, hr, hp]
    have hlt : ((unpinned rs).filter (before rs · r)).length < (unpinned rs).length := by
      apply List.length_filter_lt_length_iff_exists.mpr
      exact ⟨r, hm, by simp [before, newer_irrefl]⟩
    simp only [kept, hp, Bool.false_or, decide_eq_true_eq]
    omega

-- The recap just saved always survives its own cleanup.
theorem newest_kept (rs : List Recap) (r : Recap)
    (h : ∀ o ∈ unpinned rs, newer o r = false) : kept rs r = true := by
  have ho : older rs r = false := by
    simp only [older, List.any_eq_false]
    intro o hm
    simp [h o hm]
  have he : (unpinned rs).filter (before rs · r) = [] := by
    apply List.filter_eq_nil_iff.mpr
    intro o hm
    simp [before, ho, h o hm]
  simp [kept, he, limit]

end Retention

open Retention

def parse (s : String) : Option Recap :=
  match (s.splitOn ":").map String.toNat? with
  | [some id, some session, some recorded, some pinned] => some ⟨id, session, recorded, pinned == 1⟩
  | _ => none

-- One project per argument, "id:session:recorded:pinned,..."; prints the ids kept.
def main (args : List String) : IO Unit := do
  for arg in args do
    let some rs := (arg.splitOn ",").mapM parse | throw (IO.userError "invalid recap")
    IO.println (",".intercalate ((rs.filter (kept rs)).map (toString ·.id)))
