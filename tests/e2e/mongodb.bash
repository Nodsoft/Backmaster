#!/usr/bin/env bash
# Sourced by run.bash when the MongoDB driver is bundled. The same isolated
# exporter and Consul agent are reused. The two data directories are new.
mongo_drills() (
    set -Eeuo pipefail
    : "${tmp:?}" "${core:?}" "${exporter:?}"
    local dir="$tmp/mongo" port source_uri target_uri password format gzip layout
    local name dest db path expected
    local -a args
    mkdir "$dir" "$dir/source"
    port=$((20000 + RANDOM))
    source_uri="mongodb://127.0.0.1:$port/?serverSelectionTimeoutMS=5000"
    target_uri="mongodb://127.0.0.1:$((port+1))/?serverSelectionTimeoutMS=5000"
    password=$(openssl rand -hex 24)
    # Invoked by the subshell EXIT trap.
    # shellcheck disable=SC2317
    stop_mongo() {
        local folder
        for folder in "$tmp/mongo/source" "$tmp/mongo"/target-*; do
            if [[ -s $folder/mongod.lock ]]; then
                mongod --dbpath "$folder" --shutdown >/dev/null || :
            fi
        done
    }
    trap stop_mongo EXIT
    start_mongo() {
        local folder=$1 listen=$2
        shift 2
        mongod --dbpath "$folder" --port "$listen" --bind_ip 127.0.0.1 \
            --nounixsocket --logpath "$folder.log" --fork "$@" >/dev/null
    }
    start_mongo "$dir/source" "$port"
    TEST_PASSWORD="$password" mongosh "$source_uri" --quiet --norc --eval '
        db.getSiblingDB("admin").createUser({user:"backup",pwd:process.env.TEST_PASSWORD,roles:["root"]});
        const app=db.getSiblingDB("application");
        app.widgets.insertOne({value:42});
        app.widgets.createIndex({value:1},{unique:true});
        app.createRole({role:"reader",privileges:[{resource:{db:"application",collection:"widgets"},
            actions:["find"]}],roles:[]});
        app.createUser({user:"tester",pwd:process.env.TEST_PASSWORD,roles:["reader"]});
        db.getSiblingDB("secondary").notes.insertOne({note:"other"});
    ' >/dev/null
    mongod --dbpath "$dir/source" --shutdown >/dev/null
    openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' \
        -addext 'subjectAltName=IP:127.0.0.1' -keyout "$dir/key" -out "$dir/ca" 2>/dev/null
    cat "$dir/key" "$dir/ca" >"$dir/server"
    start_mongo "$dir/source" "$port" --auth --tlsMode requireTLS \
        --tlsCertificateKeyFile "$dir/server" --tlsCAFile "$dir/ca" --tlsAllowConnectionsWithoutCertificates
    printf 'MONGODB_USERNAME=backup\nMONGODB_PASSWORD=%s\n' "$password" >"$dir/secret"
    for format in archive directory; do
        for gzip in true false; do
            # Verify complete and selective dumps in each format.
            if [[ $gzip == true ]]; then
                expected=2
                layout=files
            else
                expected=1
                layout=tar.gz
            fi
            write_config logical custom "$layout" /mongodb
            sed -i 's/^DRIVER=postgres/DRIVER=mongodb/' "$tmp/config/instances.d/test.env"
            echo "DRIVER_SECRET_FILE=$dir/secret" >>"$tmp/config/instances.d/test.env"
            cat >"$tmp/source.env" <<EOF
MONGODB_URI='$source_uri'
MONGODB_TLS_CA_FILE=$dir/ca
MONGODB_DUMP_FORMAT=$format
MONGODB_GZIP=$gzip
MONGODB_DUMP_DB_USERS_AND_ROLES=true
EOF
            if [[ $expected == 1 ]]; then echo MONGODB_DATABASE_INCLUDE=application >>"$tmp/source.env"; fi
            "$core" connectivity test
            "$core" run test --force >"$tmp/run.log"
            "$core" health test
            name=$(sed -nE 's/.*action=export_complete .*backup_name=([^ ]+).*/\1/p' "$tmp/run.log")
            [[ $name =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{3,}$ ]]
            dest="$dir/download-$format-$gzip"
            fetch_backup "$name" "$dest" "$layout" mongodb /mongodb
            jq -e --argjson count "$expected" '(.databases | length)==$count' \
                "$dest/payload/databases.json" >/dev/null
            mkdir "$dir/target-$format-$gzip"
            start_mongo "$dir/target-$format-$gzip" "$((port+1))"
            while IFS=$'\t' read -r db path; do
                args=(--uri="$target_uri" --db="$db" --restoreDbUsersAndRoles)
                if [[ $gzip == true ]]; then args+=(--gzip); fi
                if [[ $format == archive ]]; then
                    args+=(--archive="$dest/payload/$path")
                else
                    args+=("$dest/payload/$path/$db")
                fi
                mongorestore "${args[@]}" >/dev/null
            done < <(jq -r '.databases[] | [.database,.path] | @tsv' "$dest/payload/databases.json")
            EXPECTED="$expected" mongosh "$target_uri" --quiet --norc --eval '
                const app=db.getSiblingDB("application");
                if(app.widgets.countDocuments({value:42})!==1 ||
                    !app.widgets.getIndexes().some(i=>i.name==="value_1" && i.unique) ||
                    !app.getRole("reader") || !app.getUser("tester") ||
                    db.getSiblingDB("secondary").notes.countDocuments({note:"other"})!==Number(process.env.EXPECTED)-1)
                    throw Error("restored MongoDB data, index or privileges differ");
            ' >/dev/null
            mongod --dbpath "$dir/target-$format-$gzip" --shutdown >/dev/null
            echo "Restored $name ($exporter MongoDB $format gzip=$gzip)"
        done
    done
)
