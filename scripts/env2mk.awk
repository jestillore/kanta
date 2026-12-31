# Turns the KEY=value lines of .env into Make assignments, which the Makefile
# passes to $(eval).
# "?=" keeps a variable already set in the shell, so the shell wins over .env.
# Optional quotes around a value are removed; "export KEY=value" works too.
/^[[:space:]]*(#|$)/ { next }
/^[[:space:]]*(export[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*=/ {
  line = $0
  sub(/^[[:space:]]*(export[[:space:]]+)?/, "", line)
  eq = index(line, "=")
  name = substr(line, 1, eq - 1)
  val = substr(line, eq + 1)
  if (val ~ /^".*"$/ || val ~ /^'.*'$/) val = substr(val, 2, length(val) - 2)
  gsub(/\$/, "$$", val)   # $(eval) expands once, so a literal $ is written $$
  gsub(/#/, "\\#", val)   # # would start a Make comment
  print name " ?= " val
  print "export " name
}
