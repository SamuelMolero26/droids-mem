import Init.Omega
import Std.Internal.Rat

set_option warningAsError true

open Std.Internal

-- none is an excluded fixture; some 0 is a scored miss.
def scoredRanks (fixtures : List (Option Nat)) : List Nat :=
  fixtures.filterMap id

def hitsAt (k : Nat) : List Nat → Nat
  | [] => 0
  | rank :: rest => (if 0 < rank ∧ rank ≤ k then 1 else 0) + hitsAt k rest

theorem excluded_fixture_does_not_change_denominator (fixtures : List (Option Nat)) :
    scoredRanks (none :: fixtures) = scoredRanks fixtures := rfl

theorem missed_target_counts_in_denominator (fixtures : List (Option Nat)) :
    (scoredRanks (some 0 :: fixtures)).length = (scoredRanks fixtures).length + 1 := rfl

theorem hits_cannot_exceed_scored_count (k : Nat) (ranks : List Nat) :
    hitsAt k ranks ≤ ranks.length := by
  induction ranks with
  | nil => simp [hitsAt]
  | cons rank rest ih =>
    simp only [hitsAt, List.length_cons]
    split <;> omega

theorem hits_are_monotone (small large : Nat) (h : small ≤ large) (ranks : List Nat) :
    hitsAt small ranks ≤ hitsAt large ranks := by
  induction ranks with
  | nil => simp [hitsAt]
  | cons rank rest ih =>
    simp only [hitsAt]
    split <;> split <;> omega

def reciprocalRank (rank : Nat) : Rat :=
  if rank = 0 then 0 else mkRat 1 rank

theorem scored_miss_contributes_zero (k : Nat) :
    hitsAt k [0] = 0 ∧ reciprocalRank 0 = 0 := by
  simp [hitsAt, reciprocalRank]

def ratioOrZero (numerator : Rat) (denominator : Nat) : Rat :=
  if denominator = 0 then 0 else numerator / mkRat (Int.ofNat denominator) 1

def recallAt (k : Nat) (ranks : List Nat) : Rat :=
  ratioOrZero (mkRat (Int.ofNat (hitsAt k ranks)) 1) ranks.length

def meanReciprocalRank (ranks : List Nat) : Rat :=
  ratioOrZero (ranks.foldl (fun sum rank => sum + reciprocalRank rank) 0) ranks.length

def main (args : List String) : IO Unit := do
  let fixtures ← args.mapM fun arg => do
    if arg == "excluded" then
      pure none
    else
      let some rank := arg.toNat? | throw (IO.userError s!"invalid rank: {arg}")
      pure (some rank)
  let ranks := scoredRanks fixtures
  IO.println s!"{ranks.length} {recallAt 1 ranks} {recallAt 5 ranks} {recallAt 10 ranks} {meanReciprocalRank ranks}"
