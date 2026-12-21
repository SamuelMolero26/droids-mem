set_option warningAsError true

-- graph_symbol's caller rows. Symbols are numbers; order is display order.
structure Graph where
  order : List Nat
  test : Nat → Bool
  calls : Nat → Nat → Bool -- caller, callee

-- Tests are reported apart unless the queried symbol is itself in a test file.
def visible (g : Graph) (apart : Bool) (s : Nat) : Bool := !(apart && g.test s)

def level (g : Graph) (apart : Bool) (seen frontier : List Nat) : List Nat :=
  g.order.filter fun s => visible g apart s && (!seen.contains s && frontier.any (g.calls s))

def walk (g : Graph) (apart : Bool) : Nat → Nat → List Nat → List Nat → List (Nat × Nat)
  | 0, _, _, _ => []
  | n + 1, d, seen, frontier =>
    let next := level g apart seen frontier
    next.map (·, d) ++ walk g apart n (d + 1) (next ++ seen) next

def callerRows (g : Graph) (start depth : Nat) : List (Nat × Nat) :=
  walk g (!g.test start) depth 1 [start] [start]

def shown (g : Graph) (start depth cap : Nat) : List (Nat × Nat) :=
  (callerRows g start depth).take cap

def truncated (g : Graph) (start depth cap : Nat) : Bool :=
  decide (cap < (callerRows g start depth).length)

def testCallers (g : Graph) (start : Nat) : List Nat :=
  if g.test start then [] else g.order.filter fun s => g.test s && g.calls s start

-- Every symbol that calls start at any distance, tests included.
def transitive (g : Graph) (start : Nat) : List (Nat × Nat) :=
  walk g false g.order.length 1 [start] [start]

-- The intended answer, independent of the walk: s calls x through k calls.
inductive Chain (g : Graph) (apart : Bool) : Nat → Nat → Nat → Prop
  | refl (x : Nat) : Chain g apart x 0 x
  | step {x y k s : Nat} : y ∈ g.order → visible g apart y = true → g.calls y x = true →
      Chain g apart y k s → Chain g apart x (k + 1) s

theorem mem_level {g : Graph} {apart : Bool} {seen frontier : List Nat} {s : Nat} :
    s ∈ level g apart seen frontier ↔
      s ∈ g.order ∧ visible g apart s = true ∧ s ∉ seen ∧ ∃ t ∈ frontier, g.calls s t = true := by
  simp [level]

-- Symbols already expanded have all their callers in seen.
def Expanded (g : Graph) (apart : Bool) (seen frontier : List Nat) : Prop :=
  ∀ t ∈ seen, t ∉ frontier → ∀ s ∈ g.order, visible g apart s = true → g.calls s t = true → s ∈ seen

theorem caller_seen {g : Graph} {apart : Bool} {seen frontier : List Nat} {x y : Nat}
    (inv : Expanded g apart seen frontier) (hx : x ∈ seen) (hy : y ∈ g.order)
    (hv : visible g apart y = true) (hc : g.calls y x = true) :
    y ∈ level g apart seen frontier ++ seen := by
  by_cases h : y ∈ seen
  · simp [h]
  · by_cases hf : x ∈ frontier
    · exact List.mem_append_left _ (mem_level.mpr ⟨hy, hv, h, x, hf, hc⟩)
    · exact absurd (inv x hx hf y hy hv hc) h

theorem expanded_next {g : Graph} {apart : Bool} {seen frontier : List Nat}
    (inv : Expanded g apart seen frontier) :
    Expanded g apart (level g apart seen frontier ++ seen) (level g apart seen frontier) := by
  intro t ht hn s hs hv hc
  exact caller_seen inv ((List.mem_append.mp ht).resolve_left hn) hs hv hc

theorem expanded_start (g : Graph) (apart : Bool) (start : Nat) :
    Expanded g apart [start] [start] := fun _ ht hn => absurd ht hn

theorem mem_walk_succ {g : Graph} {apart : Bool} {n d : Nat} {seen frontier : List Nat} {s : Nat}
    (h : s ∈ level g apart seen frontier ++ seen ∨
      s ∈ (walk g apart n (d + 1) (level g apart seen frontier ++ seen)
        (level g apart seen frontier)).map Prod.fst) :
    s ∈ seen ∨ s ∈ (walk g apart (n + 1) d seen frontier).map Prod.fst := by
  simp only [walk, List.map_append, List.map_map, List.mem_append] at h ⊢
  rcases h with (h | h) | h
  · exact .inr (.inl (by simpa using h))
  · exact .inl h
  · exact .inr (.inr h)

theorem walk_complete {g : Graph} {apart : Bool} (n : Nat) :
    ∀ {d : Nat} {seen frontier : List Nat} {x k s : Nat}, Expanded g apart seen frontier →
      x ∈ seen → Chain g apart x k s → k ≤ n →
      s ∈ seen ∨ s ∈ (walk g apart n d seen frontier).map Prod.fst := by
  induction n with
  | zero =>
    intro d seen frontier x k s _ hx hc hk
    cases hc with
    | refl => exact .inl hx
    | step => omega
  | succ n ih =>
    intro d seen frontier x k s inv hx hc hk
    cases hc with
    | refl => exact .inl hx
    | step hy hv hcall rest =>
      exact mem_walk_succ (ih (expanded_next inv) (caller_seen inv hx hy hv hcall) rest (by omega))

-- Every caller within depth is a row, however many tests there are.
theorem rows_complete {g : Graph} {start depth k s : Nat} (h : s ≠ start) (hk : k ≤ depth)
    (hc : Chain g (!g.test start) start k s) : s ∈ (callerRows g start depth).map Prod.fst :=
  (walk_complete depth (expanded_start _ _ _) (by simp) hc hk).resolve_left (by simpa using h)

-- An answer that does not say truncated hides nothing.
theorem untruncated_complete {g : Graph} {start depth cap k s : Nat}
    (ht : truncated g start depth cap = false) (h : s ≠ start) (hk : k ≤ depth)
    (hc : Chain g (!g.test start) start k s) : s ∈ (shown g start depth cap).map Prod.fst := by
  have fits : (callerRows g start depth).length ≤ cap := by simpa [truncated] using ht
  rw [shown, List.take_of_length_le fits]
  exact rows_complete h hk hc

-- Tests cannot take a production caller's place: two graphs that differ only in
-- their tests show the same rows under every cap.
theorem walk_ignores_tests {g g' : Graph}
    (ho : g.order.filter (visible g true) = g'.order.filter (visible g' true))
    (hc : ∀ s t, g.test s = false → g.test t = false → g.calls s t = g'.calls s t) (n : Nat) :
    ∀ {d : Nat} {seen frontier : List Nat}, (∀ t ∈ frontier, g.test t = false) →
      walk g true n d seen frontier = walk g' true n d seen frontier := by
  induction n with
  | zero => intros; rfl
  | succ n ih =>
    intro d seen frontier hf
    have same : level g true seen frontier = level g' true seen frontier := by
      have split : ∀ g : Graph, level g true seen frontier =
          (g.order.filter (visible g true)).filter
            fun s => !seen.contains s && frontier.any (g.calls s) := by
        intro g
        rw [List.filter_filter]
        exact List.filter_congr fun s _ => Bool.and_comm ..
      rw [split g, split g', ← ho]
      apply List.filter_congr
      intro s hs
      have hs' : g.test s = false := by simpa [visible] using (List.mem_filter.mp hs).2
      have edges : frontier.any (g.calls s) = frontier.any (g'.calls s) := by
        rw [Bool.eq_iff_iff, List.any_eq_true, List.any_eq_true]
        constructor <;> rintro ⟨t, h, e⟩ <;> refine ⟨t, h, ?_⟩
        · rw [← hc s t hs' (hf t h)]; exact e
        · rw [hc s t hs' (hf t h)]; exact e
      rw [edges]
    simp only [walk, same]
    rw [ih]
    intro t h
    rw [← same] at h
    simpa [visible] using (mem_level.mp h).2.1

theorem tests_never_hide {g g' : Graph} {start : Nat} (ht : g.test = g'.test)
    (hp : g.test start = false)
    (ho : g.order.filter (visible g true) = g'.order.filter (visible g' true))
    (hc : ∀ s t, g.test s = false → g.test t = false → g.calls s t = g'.calls s t)
    (depth cap : Nat) : shown g start depth cap = shown g' start depth cap := by
  have hp' : g'.test start = false := ht ▸ hp
  simp only [shown, callerRows, hp, hp']
  exact congrArg (List.take cap) (walk_ignores_tests ho hc depth (by simp [hp]))

-- Splitting tests off loses no direct caller.
theorem direct_callers_reported {g : Graph} {start depth s : Nat} (hd : 0 < depth)
    (ho : s ∈ g.order) (h : s ≠ start) (hc : g.calls s start = true) :
    s ∈ (callerRows g start depth).map Prod.fst ∨ s ∈ testCallers g start := by
  by_cases hv : visible g (!g.test start) s = true
  · exact .inl (rows_complete h hd (.step ho hv hc (.refl s)))
  · right
    have ⟨hp, hs⟩ : g.test start = false ∧ g.test s = true := by simpa [visible] using hv
    simp [testCallers, hp, ho, hs, hc]

theorem walk_sound {g : Graph} {apart : Bool} (n : Nat) :
    ∀ {d : Nat} {seen frontier : List Nat} {r : Nat × Nat}, r ∈ walk g apart n d seen frontier →
      r.1 ∈ g.order ∧ visible g apart r.1 = true ∧ r.1 ∉ seen := by
  induction n with
  | zero => intro d seen frontier r h; simp [walk] at h
  | succ n ih =>
    intro d seen frontier r h
    simp only [walk, List.mem_append, List.mem_map] at h
    rcases h with ⟨s, hs, rfl⟩ | h
    · have := mem_level.mp hs; exact ⟨this.1, this.2.1, this.2.2.1⟩
    · have := ih h; exact ⟨this.1, this.2.1, fun hs => this.2.2 (List.mem_append_right _ hs)⟩

theorem no_test_rows {g : Graph} {start depth cap : Nat} (hp : g.test start = false)
    {r : Nat × Nat} (h : r ∈ shown g start depth cap) : g.test r.1 = false := by
  have := (walk_sound depth (List.mem_of_mem_take h)).2.1
  simpa [visible, hp] using this

-- A symbol in a call cycle is not its own transitive caller.
theorem transitive_excludes_self (g : Graph) (start : Nat) :
    start ∉ (transitive g start).map Prod.fst := by
  intro h
  obtain ⟨r, hr, rfl⟩ := List.mem_map.mp h
  exact (walk_sound _ hr).2.2 (by simp)

theorem closed_chain {g : Graph} {apart : Bool} {seen : List Nat}
    (closed : ∀ t ∈ seen, ∀ s ∈ g.order, visible g apart s = true → g.calls s t = true → s ∈ seen)
    {x k s : Nat} (hc : Chain g apart x k s) (hx : x ∈ seen) : s ∈ seen := by
  induction hc with
  | refl => exact hx
  | step hy hv hcall _ ih => exact ih (closed _ hx _ hy hv hcall)

theorem walk_exhaustive {g : Graph} {apart : Bool} (n : Nat) :
    ∀ {d : Nat} {seen frontier : List Nat} {x k s : Nat}, Expanded g apart seen frontier →
      (g.order.filter fun s => !seen.contains s).length ≤ n → x ∈ seen → Chain g apart x k s →
      s ∈ seen ∨ s ∈ (walk g apart n d seen frontier).map Prod.fst := by
  induction n with
  | zero =>
    intro d seen frontier x k s _ hn hx hc
    have none := List.filter_eq_nil_iff.mp (List.length_eq_zero_iff.mp (Nat.le_zero.mp hn))
    exact .inl (closed_chain (fun _ _ s hs _ _ => by simpa using none s hs) hc hx)
  | succ n ih =>
    intro d seen frontier x k s inv hn hx hc
    by_cases empty : level g apart seen frontier = []
    · refine .inl (closed_chain (fun t ht s hs hv hcall => ?_) hc hx)
      simpa [empty] using caller_seen inv ht hs hv hcall
    · obtain ⟨y, hy⟩ := List.exists_mem_of_ne_nil _ empty
      apply mem_walk_succ
      refine ih (expanded_next inv) ?_ (List.mem_append_right _ hx) hc
      have sub : (g.order.filter fun s => !(level g apart seen frontier ++ seen).contains s) =
          (g.order.filter fun s => !seen.contains s).filter
            fun s => !(level g apart seen frontier).contains s := by
        rw [List.filter_filter]
        exact List.filter_congr fun s _ => by simp
      have lt := List.length_filter_lt_length_iff_exists
        (l := g.order.filter fun s => !seen.contains s)
        (p := fun s => !(level g apart seen frontier).contains s) |>.mpr
        ⟨y, by have := mem_level.mp hy; simp [this.1, this.2.2.1], by simp [hy]⟩
      rw [sub]
      omega

-- transitive_callers counts every caller at any distance.
theorem transitive_complete {g : Graph} {start k s : Nat} (h : s ≠ start)
    (hc : Chain g false start k s) : s ∈ (transitive g start).map Prod.fst :=
  (walk_exhaustive _ (expanded_start _ _ _) (List.length_filter_le ..) (by simp) hc).resolve_left
    (by simpa using h)

-- Each argument is start:depth:cap:symbols:edges. A symbol is P or T (test),
-- then s or o (same or other package); edges are caller-callee pairs.
def main (args : List String) : IO Unit := do
  for arg in args do
    let [start, depth, cap, symbols, edges] := arg.splitOn ":"
      | throw (IO.userError s!"invalid case: {arg}")
    let nat (s : String) : IO Nat :=
      match s.toNat? with
      | some n => pure n
      | none => throw (IO.userError s!"invalid number: {s}")
    let symbols := (symbols.splitOn ",").toArray
    let pairs ← (if edges.isEmpty then [] else edges.splitOn ",").mapM fun e => do
      let [a, b] := e.splitOn "-" | throw (IO.userError s!"invalid edge: {e}")
      pure (← nat a, ← nat b)
    let same := fun s => (symbols[s]!).endsWith "s"
    let ids := List.range symbols.size
    let g : Graph := ⟨ids.filter same ++ ids.filter (!same ·),
      fun s => (symbols[s]!).startsWith "T", fun a b => pairs.contains (a, b)⟩
    let start ← nat start
    let depth ← nat depth
    let cap ← nat cap
    let rows := (shown g start depth cap).map fun (s, d) => s!"{s}@{d}"
    let tests := (ids.filter (testCallers g start).contains).map toString
    IO.println s!"{",".intercalate rows}|{truncated g start depth cap}|{",".intercalate tests}|{(transitive g start).length}"
