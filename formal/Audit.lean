import Lean

open Lean Elab Command
set_option warningAsError true

-- Inspect the compiled module, not the spelling of declarations in its source.
elab "#audit " mod:ident : command => do
  let env ← getEnv
  let some idx := env.getModuleIdx? mod.getId
    | throwError "missing module {mod.getId}"
  let mut count : Nat := 0
  for decl in env.header.moduleData[idx]!.constants do
    -- Code generation emits unsafe internal placeholders for specialized loops.
    -- These cannot justify a safe theorem. Audit theorem dependencies regardless.
    if decl.isAxiom && !(decl.isUnsafe && decl.name.isInternal) then
      throwError "unapproved axiom: {decl.name}"
    if wasOriginallyTheorem env decl.name then
      count := count + 1
      for ax in ← collectAxioms decl.name do
        unless #[``propext, ``Classical.choice, ``Quot.sound].contains ax do
          throwError "unapproved axiom: {ax} in {decl.name}"
  if count == 0 then
    throwError "no theorems in {mod.getId}"
  logInfo m!"{mod.getId}: audited {count} theorem declarations"
