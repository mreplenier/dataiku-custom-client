S=$(dirname "$0"); OUT=$1; shift
. "$S/env.sh"
# web_console.sh OUT.png [JS…]: the page on SINISTRES/$OBJ with the SQL console
# open (SF=1 demo for a Snowflake to send to); SQL= is typed into it first.
timeout 90 python3 $S/cdp.py "http://127.0.0.1:$RS_PORT/#project=SINISTRES&object=${OBJ:-compute_contrats_enrichis}&instance=dev" $OUT \
 'document.querySelector("#fit")?.click(); 1' \
 'document.getElementById("console-btn").click(); 1' \
 "new Promise(r=>setTimeout(r,800)).then(()=>{const c=document.getElementById('console-code'); if (${SQL+1}0) { c.value=$(python3 -c 'import json,os;print(json.dumps(os.environ.get("SQL","")))'); c.dispatchEvent(new Event('input',{bubbles:true})); c.setSelectionRange(c.value.length,c.value.length) } return 1})" \
 "$@"
