# Count statements, not basic blocks. Compare unrounded totals.
NR > 1 {
    split($1, path, "/")
    pkg = path[5]
    size[pkg] += $2
    total += $2
    if ($3 > 0) { covered[pkg] += $2; hits += $2 }
}
END {
    split("config policy manifest orchestrator", critical)
    for (i in critical) {
        pkg = critical[i]
        if (!size[pkg] || covered[pkg] * 100 < size[pkg] * 90) {
            print pkg " coverage below 90%"
            failed = 1
        }
    }
    if (!total || hits * 100 < total * 85) {
        print "aggregate coverage below 85%"
        failed = 1
    }
    exit failed
}
