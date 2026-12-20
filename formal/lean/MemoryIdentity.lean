import Init.Omega

set_option warningAsError true

namespace MemoryIdentity

-- Input is validated, scrubbed text. Project and kind are already resolved.
-- Context (what), tags, origin and visibility do not identify a lesson.
abbrev Word := List Nat
abbrev Field := List Word

structure Key where
  project : String
  kind : String
  title : Field
  learned : Field
  deriving DecidableEq

-- ASCII only, so Go can match it exactly: lowercase A-Z and drop sentence
-- punctuation at the end of a token. Everything else, including punctuation
-- inside a token and non-ASCII text, is part of the claim.
def separator (c : Char) : Bool := [' ', '\t', '\n', '\r'].contains c

def terminal (c : Char) : Bool := ['.', ',', ';', ':', '!', '?'].contains c

def token (w : List Char) : Word :=
  (w.reverse.dropWhile terminal).reverse.map (fun c => c.toLower.toNat)

def words (text : String) : Field :=
  ((text.toList.splitOnP separator).map token).filter (fun w => !w.isEmpty)

def claim (project kind title learned : String) : Key :=
  ⟨project, kind, words title, words learned⟩

def duplicate (a b : Key) : Bool := decide (a = b)

-- A save may be skipped only when all four parts agree, word for word.
theorem duplicate_iff (a b : Key) :
    duplicate a b = true ↔
      a.project = b.project ∧ a.kind = b.kind ∧
      a.title = b.title ∧ a.learned = b.learned := by
  cases a; cases b; simp [duplicate]

private def rule (title learned : String) := claim "app" "user_rule" title learned
private def tabs := rule "Indentation" "Use tabs not spaces"
private def spaces := rule "Indentation" "Use spaces not tabs"
private def shifted := rule "Indentation Use" "tabs not spaces"

#guard !duplicate tabs spaces
#guard !duplicate tabs shifted
#guard duplicate tabs (rule "INDENTATION!!!" "use  tabs\tnot spaces.")

end MemoryIdentity

-- Eight arguments per case: project, kind, title, learned for each side.
def run : List String → IO Unit
  | [] => pure ()
  | p :: k :: t :: l :: p' :: k' :: t' :: l' :: rest => do
    IO.println (MemoryIdentity.duplicate
      (MemoryIdentity.claim p k t l) (MemoryIdentity.claim p' k' t' l'))
    run rest
  | _ => throw (IO.userError "invalid case")

def main (args : List String) : IO Unit := run args
