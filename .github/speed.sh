set -eo pipefail
P=internal/infrastructure/modules/mcp
go test -c -o /tmp/new ./$P
cp $P/invoke_measure_test.go /tmp/keep.go
git checkout -q --force origin/feat/mcp-apps
rm -f $P/connections_test.go
cp /tmp/keep.go $P/invoke_measure_test.go
go test -c -o /tmp/old ./$P
for i in 1 2 3 4 5; do for v in old new; do
  /tmp/$v -test.run '^$' -test.bench . -test.benchtime 2000x -test.benchmem 2>/dev/null | grep ^Benchmark | sed "s/^/$v /"
done; done
