mod release

set quiet := true
set shell := ["bash", "-cu", "-o", "pipefail"]

import? 'local.just'

set positional-arguments

LINT_CACHE := env('GOLANGCI_LINT_CACHE', home_directory() / '.cache' / 'golangci-lint')
TEST_CACHE := env('XDG_CACHE_HOME', home_directory() / '.cache') / 'oh' / 'test'
TEST_BINARY := TEST_CACHE / sha256(justfile_directory()) / 'oh'
HARNESS_SHARD_COUNT := "8"
IN_PROCESS_SHARD_COUNT := "2"
IN_PROCESS_PATTERN := '^(TestInProcess.*|TestGolden.*InProcess)$'
GREP_TAGGED_TEST := 'TestInProcessAYoloSessionSearchesOnTheHostWithNoStandIn'
HARNESS_DURATIONS := TEST_CACHE / sha256(justfile_directory()) / 'harness-durations.tsv'
UNKNOWN_TEST_SECONDS := "0.2"
REBALANCE_RATIO := "1.25"
TEST_TIMEOUT := "5m"
TEST_BUDGET_SECONDS := "60"
SLOWEST_SHOWN := "10"

export GOLANGCI_LINT_CACHE := LINT_CACHE / sha256(justfile_directory())

[private]
help:
    just --list --unsorted --list-submodules

dev:
    watchexec --debounce 500ms just check

fmt:
    go fmt ./...

fix:
    golangci-lint run --color never --fix

# run every test, naming the failures last
test:
    #!/bin/bash
    set -euo pipefail
    RED='\e[31m'
    YELLOW='\e[33m'
    NC='\e[0m'
    SHARD_COUNT={{ HARNESS_SHARD_COUNT }}
    LOG_DIRECTORY=$(mktemp -d -t oh-test.XXXXXX)
    trap 'rm -rf "$LOG_DIRECTORY"' EXIT
    PIDS=()
    LOGS=()
    ALL_LOGS=()
    ALL_EVENTS=()
    LANE_ENVIRONMENT=()
    STATUS=0

    function terse_output {
        jq -js '
            (
                map(select(.Action == "fail" and .Test != null) | .Test | split("/")[0])
                | unique
            ) as $failed
            | .[]
            | select(.Action == "output" or .Action == "build-output")
            | select(.Test == null or ((.Test | split("/")[0]) as $top | any($failed[]; . == $top)))
            | select(.Output != "PASS\n")
            | .Output
        ' "$1"
    }

    function run_tests {
        local NAME=$1
        shift
        local LOG="$LOG_DIRECTORY/$NAME.log"
        local EVENTS="$LOG_DIRECTORY/$NAME.json"
        (
            RESULT=0
            env "${LANE_ENVIRONMENT[@]}" go test -json -timeout {{ TEST_TIMEOUT }} "$@" \
                >"$EVENTS" 2>"$LOG.stderr" || RESULT=$?
            terse_output "$EVENTS" >"$LOG"
            cat "$LOG.stderr" >>"$LOG"
            exit "$RESULT"
        ) &
        PIDS+=("$!")
        LOGS+=("$LOG")
        ALL_LOGS+=("$LOG")
        ALL_EVENTS+=("$EVENTS")
    }

    function check_test_times {
        local TIMES
        TIMES=$(
            jq -r '
                select(.Action == "pass" or .Action == "fail")
                | select(.Test != null and (.Test | contains("/") | not))
                | "\(.Elapsed)\t\(.Test)"
            ' "${ALL_EVENTS[@]}" |
                sort -rn
        )
        echo -e "${YELLOW}Slowest tests:${NC}"
        head -n {{ SLOWEST_SHOWN }} <<<"$TIMES" |
            awk -F '\t' '{ printf "  %6.1fs  %s\n", $1, $2 }'
        local OVER
        OVER=$(awk -F '\t' -v budget={{ TEST_BUDGET_SECONDS }} '$1 > budget' <<<"$TIMES")
        if [[ -n $OVER ]]; then
            echo -e "${RED}Tests over the {{ TEST_BUDGET_SECONDS }}s budget:${NC}"
            awk -F '\t' '{ printf "  %6.1fs  %s\n", $1, $2 }' <<<"$OVER"
            STATUS=1
        fi
    }

    function harness_lanes {
        local COUNT=$1
        shift
        local DURATIONS={{ quote(HARNESS_DURATIONS) }}
        if [[ ! -f $DURATIONS ]]; then
            DURATIONS=/dev/null
        fi
        printf '%s\n' "$@" |
            awk -F '\t' -v durations="$DURATIONS" -v unknown={{ UNKNOWN_TEST_SECONDS }} '
                FILENAME == durations { seconds[$2] = $1; next }
                { printf "%s\t%s\n", ($1 in seconds ? seconds[$1] : unknown), $1 }
            ' "$DURATIONS" - |
            sort -t $'\t' -k1,1nr -k2,2 |
            awk -F '\t' -v count="$COUNT" '
                {
                    lane = 0
                    for (candidate = 1; candidate < count; candidate++) {
                        if (load[candidate] < load[lane]) {
                            lane = candidate
                        }
                    }
                    load[lane] += $1
                    pattern[lane] = pattern[lane] (pattern[lane] == "" ? "" : "|") $2
                }
                END { for (lane = 0; lane < count; lane++) print pattern[lane] }
            '
    }

    function record_harness_durations {
        local DURATIONS={{ quote(HARNESS_DURATIONS) }}
        local LANE_EVENTS=("$LOG_DIRECTORY"/harness-*.json)
        local RECORDED_EVENTS=("${LANE_EVENTS[@]}" "$LOG_DIRECTORY"/in-process-*.json)
        local TOP_LEVEL='select(.Action == "pass" or .Action == "fail")
            | select(.Test != null and (.Test | contains("/") | not))'
        local IS_UNBALANCED
        IS_UNBALANCED=$(
            for EVENTS in "${LANE_EVENTS[@]}"; do
                jq -s "[.[] | $TOP_LEVEL | .Elapsed] | add // 0" "$EVENTS"
            done |
                awk -v ratio={{ REBALANCE_RATIO }} '
                    { total += $1; if ($1 > longest) longest = $1 }
                    END { print (longest > ratio * total / NR) ? "yes" : "no" }
                '
        )
        if [[ -f $DURATIONS && $IS_UNBALANCED == no ]]; then
            return
        fi
        mkdir -p "$(dirname "$DURATIONS")"
        jq -r "$TOP_LEVEL | \"\\(.Elapsed)\\t\\(.Test)\"" "${RECORDED_EVENTS[@]}" |
            sort -rn >"$DURATIONS"
    }

    function wait_for_tests {
        for I in "${!PIDS[@]}"; do
            if ! wait "${PIDS[$I]}"; then
                STATUS=1
            fi
            cat "${LOGS[$I]}"
        done
        PIDS=()
        LOGS=()
    }

    echo -e "${YELLOW}Preparing tests…${NC}"
    PACKAGE_LIST=$(go list ./...)
    mapfile -t PACKAGES < <(
        printf '%s\n' "$PACKAGE_LIST" |
            grep -vx 'crdx.org/oh/internal/app/harness'
    )
    HARNESS_TEST_LIST=$(go test ./internal/app/harness -list '.')
    mapfile -t HARNESS_TESTS < <(
        printf '%s\n' "$HARNESS_TEST_LIST" |
            grep -E '^(Test|Example|Fuzz)' |
            grep -vx 'TestGoldenScenariosProduceCanonicalOutputs' |
            grep -vE {{ quote(IN_PROCESS_PATTERN) }} || true
    )
    mapfile -t IN_PROCESS_LIST < <(
        printf '%s\n' "$HARNESS_TEST_LIST" | grep -E {{ quote(IN_PROCESS_PATTERN) }} || true
    )

    export OH_TEST_BINARY='{{ TEST_BINARY }}'
    mkdir -p "$(dirname "$OH_TEST_BINARY")"
    go build -tags=oh_grep_test -o "$OH_TEST_BINARY" crdx.org/oh
    export OH_TEST_BINARY_BUILD_ID
    OH_TEST_BINARY_BUILD_ID=$(go tool buildid "$OH_TEST_BINARY")

    echo -e "${YELLOW}Running tests in parallel…${NC}"
    run_tests packages "${PACKAGES[@]}"
    mapfile -t LANES < <(harness_lanes "$SHARD_COUNT" "${HARNESS_TESTS[@]}")
    for SHARD in "${!LANES[@]}"; do
        if [[ -z ${LANES[$SHARD]} ]]; then
            continue
        fi
        run_tests "harness-$SHARD" \
            ./internal/app/harness \
            -run "^(${LANES[$SHARD]})$"
    done
    LANE_ENVIRONMENT=("OH_TEST_BINARY=$LOG_DIRECTORY/must-not-exist" "OH_TEST_BINARY_COVERAGE=")
    mapfile -t LANES < <(harness_lanes {{ IN_PROCESS_SHARD_COUNT }} "${IN_PROCESS_LIST[@]}")
    for SHARD in "${!LANES[@]}"; do
        if [[ -z ${LANES[$SHARD]} ]]; then
            continue
        fi
        run_tests "in-process-$SHARD" \
            ./internal/app/harness \
            -run "^(${LANES[$SHARD]})$"
    done
    run_tests in-process-grep \
        -tags=oh_grep_test \
        ./internal/app/harness \
        -run '^{{ GREP_TAGGED_TEST }}$'
    LANE_ENVIRONMENT=()
    wait_for_tests
    record_harness_durations

    echo -e "${YELLOW}Running scenario tests in parallel…${NC}"
    for ((SHARD = 0; SHARD < SHARD_COUNT; SHARD++)); do
        run_tests "scenarios-$SHARD" \
            ./internal/app/harness \
            -run '^TestGoldenScenariosProduceCanonicalOutputs$' \
            -session-golden-shard "$SHARD" \
            -session-golden-shard-count "$SHARD_COUNT"
    done
    wait_for_tests

    check_test_times

    if [[ $STATUS -ne 0 ]]; then
        echo -e "${RED}Failed:${NC}"
        grep -hE '^ *--- FAIL|^FAIL\s|^panic: ' "${ALL_LOGS[@]}" || true
    fi
    exit "$STATUS"

# exercise clearing, stopping, undo, quitting and help
test-shortcuts rounds='1':
    go test ./internal/app/harness -count={{ rounds }} \
        -run '^Test(TakingBack|TurnUndo|Control[CD]|EscapeThrough|ShortcutHelpThrough)'

# run the migrated tests with no oh executable available
test-inprocess race='false':
    #!/bin/bash
    set -euo pipefail
    DIRECTORY=$(mktemp -d -t oh-inprocess.XXXXXX)
    trap 'rm -rf "$DIRECTORY"' EXIT
    export OH_TEST_BINARY="$DIRECTORY/must-not-exist"
    export OH_TEST_BINARY_COVERAGE=
    go test \
        ./internal/app/harness \
        ./internal/app/cli \
        ./internal/app/config \
        ./internal/app/ctl/analyse \
        ./internal/app/toolresult \
        -race={{ quote(race) }} -count=1 -run '^(TestInProcess|TestGolden.*InProcess$)' -v
    go test -tags=oh_grep_test ./internal/app/harness \
        -race={{ quote(race) }} -count=1 \
        -run '^{{ GREP_TAGGED_TEST }}$'

# run the suite rounds times, width at once, and report every test that failed
flakes rounds='3' width='4' *packages:
    ./script/flakes {{ rounds }} {{ width }} {{ packages }}

# run the sandbox tests without privs
sandbox *args:
    #!/bin/bash
    set -euo pipefail
    GREEN='\e[32m'
    NC='\e[0m'
    if (exec 3>>/proc/self/uid_map) 2>/dev/null; then
        echo -e "${GREEN}this machine can map a namespace, so the sandbox tests ran for real${NC}"
        exit 0
    fi
    PACKAGES=(
        ./internal/sandbox
        ./internal/sandbox/keeper
        ./internal/app/shell
        ./internal/app/segment/gitStatus
        ./pkg/toolbox/bash
    )
    if [[ $# -gt 0 ]]; then
        PACKAGES=("$@")
    fi
    export IO_SANDBOX_TEST_UNMAPPED=1
    go test -count=1 "${PACKAGES[@]}"

# run a fuzzing campaign against one target, for a minute unless told otherwise
fuzz package target time='1m':
    go test ./{{ package }} -run '^$' -fuzz '^{{ target }}$' -fuzztime {{ time }}

# generate every golden
golden:
    #!/bin/bash
    set -euo pipefail
    RED='\e[31m'
    GREEN='\e[32m'
    YELLOW='\e[33m'
    NC='\e[0m'

    PIDS=()
    LOGS=()
    trap 'rm -f "${LOGS[@]}"' EXIT
    export OH_TEST_BINARY='{{ TEST_BINARY }}'
    mkdir -p "$(dirname "$OH_TEST_BINARY")"
    go build -tags=oh_grep_test -o "$OH_TEST_BINARY" crdx.org/oh
    export OH_TEST_BINARY_BUILD_ID
    OH_TEST_BINARY_BUILD_ID=$(go tool buildid "$OH_TEST_BINARY")

    function generate_goldens {
        local LOG
        LOG=$(mktemp -t io-golden.XXXXXX)
        go test "$@" -count=1 -update >"$LOG" 2>&1 &
        PIDS+=("$!")
        LOGS+=("$LOG")
    }

    echo -e "${YELLOW}Generating goldens…${NC}"

    # isolate shards because the generator harness mutates process-wide state
    for PATTERN in '[A-D]' '[E-L]' '[M-R]' '[S-Z]'; do
        generate_goldens \
            ./internal/app/harness \
            -run "^TestGolden${PATTERN}" \
            -skip-session-goldens
    done
    for ((SHARD = 0; SHARD < {{ HARNESS_SHARD_COUNT }}; SHARD++)); do
        generate_goldens \
            ./internal/app/harness \
            -run '^TestGoldenScenariosProduceCanonicalOutputs$' \
            -session-golden-shard "$SHARD" \
            -session-golden-shard-count {{ HARNESS_SHARD_COUNT }}
    done

    generate_goldens \
        ./internal/app/cli \
        ./internal/app/commands \
        ./internal/app/demo \
        ./internal/app/menu \
        ./internal/app/model \
        ./internal/app/model/picker \
        ./internal/app/onboarding \
        ./internal/app/painter \
        ./internal/app/preview \
        ./internal/app/segment/subUsage \
        ./internal/app/sessions \
        ./internal/app/sessions/picker \
        ./internal/app/shell \
        ./internal/app/toolresult \
        ./internal/app/usage \
        ./internal/app/ctl \
        ./internal/app/ctl/analyse \
        ./internal/app/ctl/check \
        ./internal/app/ctl/complete \
        ./internal/app/ctl/gc \
        ./internal/app/ctl/migrate \
        ./internal/app/ctl/regenerate \
        ./internal/app/ctl/sessions \
        ./pkg/session \
        ./pkg/tool/command \
        ./pkg/toolbox/bash \
        ./pkg/toolbox/read \
        -run '^TestGolden'

    STATUS=0
    for i in "${!PIDS[@]}"; do
        if ! wait "${PIDS[$i]}"; then
            cat "${LOGS[$i]}"
            STATUS=1
        fi
    done
    if [[ $STATUS -eq 0 ]]; then
        echo -e "${GREEN}Goldens generated${NC}"
    else
        echo -e "${RED}Golden generation failed${NC}"
    fi
    exit "$STATUS"

# what every package covers, least covered first
cov *args:
    #!/bin/bash
    set -euo pipefail
    PROFILE=$(mktemp -t io-cover.XXXXXX)
    BINARY=$(mktemp -d -t io-cover-binary.XXXXXX)
    trap 'rm -rf "$PROFILE" "$BINARY"' EXIT
    export OH_TEST_BINARY_COVERAGE="$BINARY"
    go test ./... -coverpkg=./... -coverprofile="$PROFILE" -count=1 > /dev/null
    go tool covdata textfmt -i="$BINARY" -o "$BINARY/profile"
    tail -n +2 "$BINARY/profile" >> "$PROFILE"
    if [[ $# -gt 0 ]]; then
        go tool cover -func="$PROFILE" | grep -E "$1" | grep -v " 100.0%$"
        exit
    fi
    ./script/coverage "$PROFILE"

# save package and executable coverage in one profile
covprofile profile:
    #!/bin/bash
    set -euo pipefail
    PROFILE={{ quote(profile) }}
    BINARY=$(mktemp -d -t oh-cover-binary.XXXXXX)
    trap 'rm -rf "$BINARY"' EXIT
    mkdir -p "$(dirname "$PROFILE")"
    export OH_TEST_BINARY_COVERAGE="$BINARY"
    go test ./... -coverpkg=./... -coverprofile="$PROFILE" -count=1
    go test -tags=oh_grep_test ./internal/app/harness \
        -coverpkg=./... -coverprofile="$BINARY/grep.profile" \
        -count=1 -run '^TestInProcessAYoloSessionSearchesOnTheHostWithNoStandIn$'
    tail -n +2 "$BINARY/grep.profile" >> "$PROFILE"
    go tool covdata textfmt -i="$BINARY" -o "$BINARY/profile"
    tail -n +2 "$BINARY/profile" >> "$PROFILE"
    python3 - "$PROFILE" <<'PY'
    import pathlib
    import runpy
    import sys
    path = pathlib.Path(sys.argv[1])
    with path.open() as profile:
        mode = profile.readline()
    blocks = runpy.run_path('script/coverage')['read_blocks'](path)
    with path.open('w') as profile:
        profile.write(mode)
        for location, (statements, hits) in sorted(blocks.items()):
            profile.write(f'{location} {statements} {hits}\n')
    PY

# open the coverage of one package in a browser
covhtml package:
    #!/bin/bash
    set -euo pipefail
    PROFILE=$(mktemp -t io-cover.XXXXXX)
    BINARY=$(mktemp -d -t io-cover-binary.XXXXXX)
    trap 'rm -rf "$PROFILE" "$BINARY"' EXIT
    export OH_TEST_BINARY_COVERAGE="$BINARY"
    go test ./... -coverpkg=./{{ package }}/... -coverprofile="$PROFILE" -count=1 > /dev/null
    go tool covdata textfmt -i="$BINARY" -pkg=crdx.org/oh/{{ package }}/... -o "$BINARY/profile"
    tail -n +2 "$BINARY/profile" >> "$PROFILE"
    go tool cover -html="$PROFILE"

check:
    steps fmt vet lint1 lint2 lint3 mega test sandbox

# download the API references for each wire format
refs:
    #!/bin/bash
    set -euo pipefail
    GREEN='\e[32m'
    NC='\e[0m'
    for SOURCES in pkg/wire/*/*/reference/sources.txt; do
        DIRECTORY="$(dirname "$SOURCES")"
        while read -r NAME ADDRESS; do
            if [[ -z "$NAME" || "$NAME" == \#* ]]; then
                continue
            fi
            curl -fsSL --retry 2 -o "$DIRECTORY/$NAME" "$ADDRESS"
            echo -e "${GREEN}${DIRECTORY}/${NAME}${NC} $(wc -c < "$DIRECTORY/$NAME")B"
        done < "$SOURCES"
        mega -x "$DIRECTORY"
    done

oh *args:
    go run . "$@"

[private]
mega:
    mega

[private]
vet:
    go vet ./...

[private]
lint1:
    golangci-lint run --color never

[private]
lint2:
    #!/bin/bash
    set -euo pipefail
    STATUS=0
    OUTPUT="$(fd -tf -g '*.go' | xargs gopls check -severity=hint 2>&1)" || STATUS=$?
    if [[ $STATUS -ne 0 || -n "$OUTPUT" ]]; then
        echo "$OUTPUT"
        exit 1
    fi

[private]
lint3:
    fd -tf -e go -X go run ./internal/lint/receivername
    fd -tf -e go -X go run ./internal/lint/stdstream
    fd -tf -e go -X go run ./internal/lint/importalias
    fd -tf -e go -X go run ./internal/lint/abbreviation
    fd -tf -e go -X go run ./internal/lint/boolname
    fd -tf -e go -E '*_test.go' -X go run ./internal/lint/adjective
    fd -tf -e go -E '*_test.go' -X go run ./internal/lint/palette
