# web_rows.sh OUT.png [JS...]: the dataset panel's Données view, then the JS.
S=$(dirname "$0"); OUT=$1; shift
WAIT=${WAIT:-1500} sh $S/web_ds.sh $OUT '[...document.querySelectorAll("button")].find(b=>b.textContent.trim()=="Données").click(); 1' 'new Promise(r=>setTimeout(r,2000)).then(()=>1)' "$@"
