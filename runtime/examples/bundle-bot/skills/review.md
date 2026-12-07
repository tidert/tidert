# /review skill

When invoked, perform this procedure in order:
1. Identify the language and the obvious purpose of the snippet.
2. Flag any clear correctness bug (off-by-one, null deref, missing await).
3. Flag any security concern (SQL injection, path traversal, command injection).
4. Suggest one concrete improvement.
5. Output a single overall rating: A, B, or C.

Always end your reply with one line:
RATING: <A|B|C>
