#!/bin/sh
# Makes the agent's Windows installer from deploy/windows-agent/msi.tables,
# with msitools and gcab (Debian's packages of those names):
#   sh scripts/package-agent-msi.sh VERSION AGENT.exe amd64|arm64 OUT.msi
# The same inputs make the same product: its code comes from the version and
# the architecture, so the image's platforms carry equal installers.
set -eu
version=$1 exe=$2 arch=$3 out=$4
tables=$(dirname "$0")/../deploy/windows-agent/msi.tables
case $arch in
amd64) template=x64 ;;
arm64) template=Arm64 ;;
*) echo "no Windows installer for $arch" >&2; exit 1 ;;
esac
# Windows Installer knows three numbers; a development build has none.
number=$(echo "$version" | sed -n 's/^v\{0,1\}\([0-9]\{1,3\}\.[0-9]\{1,3\}\.[0-9]\{1,5\}\).*/\1/p')
number=${number:-0.0.1}
guid() {
	printf %s "$1" | sha256sum | tr a-f A-F |
		sed 's/^\(.\{8\}\)\(.\{4\}\).\(.\{3\}\).\(.\{3\}\)\(.\{12\}\).*/{\1-\2-5\3-8\4-\5}/'
}
# The program's digest is part of it: another build is another package.
sum=$(sha256sum "$exe" | cut -d' ' -f1)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp "$exe" "$work/SetupExe"
touch -d @315532800 "$work/SetupExe"
(cd "$work" && gcab -czn agent.cab SetupExe)
size=$(wc -c <"$exe" | tr -d ' ')
sed -e '/^#/d' -e "s/@VERSION@/$number/g" -e "s/@PRODUCT@/$(guid "product $number $arch $sum")/" -e "s/@SIZE@/$size/" \
	-e "s/@TEMPLATE@/$template/" -e "s/@PACKAGE@/$(guid "package $number $arch $sum")/" "$tables" |
	awk -v dir="$work" 'BEGIN { RS = ""; FS = "\n" }
		{ split($3, name, "~"); f = dir "/" name[1] ".idt"; gsub(/~/, "\t"); gsub(/\n/, "\r\n"); printf "%s\r\n", $0 >f; close(f); print f }' >"$work/list"
rm -f "$out"
# One table a run: msibuild does not take several options together.
while read -r f; do msibuild "$out" -i "$f"; done <"$work/list"
msibuild "$out" -a agent.cab "$work/agent.cab"
