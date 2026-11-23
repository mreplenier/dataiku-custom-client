# Sourced by the scripts: T = this folder, R = the repository, W = where the
# demo, its config and the captures go (under target/, so never committed).
T=$(cd "$(dirname "$0")" && pwd)
R=$(cd "$T/../.." && pwd)
W=${W:-$R/target/compare}
export W
mkdir -p "$W"
