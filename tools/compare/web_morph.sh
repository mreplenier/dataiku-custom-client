# web_morph.sh OUT.png MS: the inspector of compute_contrats_enrichis turning into
# the editor, every animation paused MS milliseconds in.
S=$(dirname "$0"); OUT=$1; MS=$2
. "$S/env.sh"
timeout 60 python3 $S/cdp.py "http://127.0.0.1:$RS_PORT/#project=SINISTRES&object=compute_contrats_enrichis&instance=dev" $OUT \
 'document.querySelector("#fit")?.click(); 1' \
 "new Promise(done => { [...document.querySelectorAll('button')].find(b=>b.textContent.trim()=='Éditer le code').click();
   const t0 = performance.now();
   const poll = () => { const a = document.getAnimations().filter(x => String(x.effect?.pseudoElement||'').includes('view-transition'));
     if (a.length || performance.now() - t0 > 2000) { document.getAnimations().forEach(x => { x.pause(); x.currentTime = $MS; }); done(a.length + ' vt anims'); }
     else requestAnimationFrame(poll); };
   requestAnimationFrame(poll); })"
