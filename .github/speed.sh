set -eo pipefail
P=internal/transport/server/mcpoauth
go test -c -o /tmp/new ./$P
cp $P/resolve_measure_test.go /tmp/keep.go
git checkout -q --force 5d872d197670c2faa66d308786ed3815aafc5507
rm -f $P/watch_measure_test.go $P/renew_test.go
cp /tmp/keep.go $P/resolve_measure_test.go
go test -c -o /tmp/old ./$P
for i in 1 2 3 4 5; do for v in old new; do
  /tmp/$v -test.run '^$' -test.bench Resolve -test.benchtime 5000x -test.benchmem | grep ^Benchmark | sed "s/^/$v /"
done; done
