# Comparer le portage au client Go

Deux vérifications, sur le DSS synthétique de la démo Go (`cmd/dku-demo` de la
branche `main`) :

- **serveur HTTP** : les mêmes requêtes au serveur Go (7799) et à `dku serve`
  (7800), réponses JSON comparées ;
- **front natif** : la page web (Chrome headless sur `dku serve`) et la fenêtre
  native (`DKU_SNAPSHOT`) capturées au même endroit, à 1400×900, puis
  regardées côte à côte. Aucune régression visuelle n'est acceptée : tailles et
  couleurs se prennent dans `src/ui/assets` (app.css, *.js), jamais inventées.

Tout ce que les scripts produisent va dans `$W` (par défaut
`target/compare`, donc hors git).

## Une fois par machine

Il faut Rust (cargo), Go, Python 3, Chrome et une session graphique
(la fenêtre native s'ouvre vraiment pour se photographier). Linux ou macOS :
`cdp.py` prend `google-chrome`, ou l'application sur macOS (`CHROME=` pour un
autre chemin) ; les scripts n'utilisent ni `sed -i` ni `timeout` de GNU. Sur un
écran Retina la capture native fait 2800×1800 : la ramener à 1400×900 avant de
la comparer.

    sh tools/compare/setup.sh

`setup.sh` sort la démo de `main` (`git archive`), la patche pour qu'elle
affiche ses adresses (`DSS dev=… prod=…`, `SNOWFLAKE …`), la compile dans
`$W/demo`, crée `$W/venv` avec Pillow et compile `dku` en debug. À relancer
après un changement de la démo sur `main`.

## À chaque comparaison

Plusieurs worktrees peuvent comparer en même temps : chacun a son `$W`, et
ses ports (`GO_PORT`, `RS_PORT`, `CDP_PORT`, par défaut 7799, 7800, 9333) ;
`fresh.sh` n'arrête que les processus de son `$W`.

    sh tools/compare/fresh.sh          # démo neuve + dku serve + $W/rscfg
    SF=1 sh tools/compare/fresh.sh     # avec le Snowflake synthétique
    DEMO_FLAGS=-latency\ 1500ms sh tools/compare/fresh.sh   # états de chargement

Serveur : une requête par ligne (`MÉTHODE chemin [corps JSON]`) :

    echo 'GET /api/flow?project=SINISTRES&instance=dev' | python3 tools/compare/compare.py

Les champs de durée sont ignorés, `null` vaut `[]`. Les horodatages de la démo
(`modifiedOn`, `lastBuilt`, `builtAt`) diffèrent d'une requête à l'autre : ce
n'est pas un écart. Pour une écriture, rejouer la même suite sur une démo neuve
par Go (`replay.py http://127.0.0.1:7799 go.jsonl < suite`), relancer
`fresh.sh`, puis par Rust (7800), et comparer. Les valeurs des requêtes doivent
être encodées comme le fait `URLSearchParams`, sinon hyper refuse.
Particularité connue : le Snowflake synthétique répond un nom de table partagé
par plusieurs projets (SINISTRES/clients) au hasard des maps Go, des deux
côtés ; comparer des distributions, pas une réponse.

Front : la page, puis la fenêtre native, au même état :

    sh tools/compare/web_ds.sh $W/web.png [JS…]        # panneau dataset (OBJ=, PROJ=, WAIT=)
    sh tools/compare/web_rows.sh $W/web.png [JS…]      # sa vue Données
    sh tools/compare/web_hist.sh / web_find.sh / web_err.sh / web_morph.sh   # éditeur de recette
    OBJ=contrats_enrichis sh tools/compare/native.sh $W/n.png "6:1235,828" 9

`cdp.py URL OUT.png [JS…]` est le pilote commun (cliquer `#fit` d'abord, comme
les scripts web : la première mise en page headless cadre faux) : chaque JS est évalué
(promesses attendues) à 600 ms d'intervalle, la capture vient en dernier.
Pour les différences au pixel, recadrer et assembler les deux PNG avec Pillow
(`$W/venv/bin/python`).

### La fenêtre native pilotée (src/app/snapshot.rs)

- `DKU_SNAPSHOT=out.png` : capture `DKU_SNAPSHOT_AFTER` secondes (entières
  seulement : « 16.2 » retombe sur 3 s) après le lancement, et jamais avant
  le dernier événement injecté : pour voir la réponse à un clic à 11 s,
  donner 13 ou plus.
- `DKU_SNAPSHOT_CLICKS="5:1235,828;7:1042,115"` : clics, `secondes:x,y` (`5:r600,400` : clic droit).
- `DKU_SNAPSHOT_TYPE="2.5:contr"` : frappe (`;` est le séparateur, il ne peut
  pas être tapé : enregistrer un tel texte par la page d'abord).
- `DKU_SNAPSHOT_KEYS="3:Ctrl+S;4:Enter"` : touches.
- `DKU_SNAPSHOT_WHEEL="5:1200,400:-300,0"` : molette (dx négatif défile à
  droite).
- `DKU_SNAPSHOT_SIZE=1400x700` : la taille de la fenêtre (1400×900 sinon) ;
  côté page, `SIZE=1400x700` devant `cdp.py`.
- `DKU_SNAPSHOT_HOLD=0.15` : horloge à pas fixe après le dernier événement,
  pour figer une animation à un instant ; côté page,
  `document.getAnimations().forEach(a => { a.pause(); a.currentTime = MS })`.
  Les captures au temps près demandent le build release (une image debug
  prend ~275 ms).

- `DKU_SNAPSHOT_FILM=1` (avec `DKU_SNAPSHOT_HOLD`) : chaque image aussi,
  du premier événement à la capture, `out-000.png`, `out-001.png`… (un
  glissé se filme ainsi, en une suite de petits glissés) ; `blink.py out.png`
  (`$W/venv/bin/python`) y cherche un clignotement : une partie de la
  fenêtre qui change une image et revient la suivante. Aucune n'est
  acceptée.

    sh tools/compare/native.sh $W/f.png "" 9 DKU_SNAPSHOT_KEYS=6:Ctrl+K DKU_SNAPSHOT_HOLD=0.5 DKU_SNAPSHOT_FILM=1
    $W/venv/bin/python tools/compare/blink.py $W/f.png

### Mesurer la cadence

`DKU_FRAMES=out.tsv` écrit une ligne par image : secondes depuis le
lancement, ms depuis l'image d'avant, ms de CPU et de GPU de l'image d'avant
(le GPU d'après `/proc/self/fdinfo`, i915 et les pilotes DRM qui le disent ;
0 ailleurs). `frames.py out.tsv DE À` en tire la cadence et les coûts. À
mesurer en release, fenêtre au premier plan (sans le focus, elle attend le
compositeur à chaque image, voir `vendor/README.md`), le reste de la machine
au calme : 60 i/s et presque rien au-delà de 20 ms sur une transition, zéro
image au repos (lire l'intervalle : il dit si quelque chose redemande des
images sans raison). Lire le fichier ralentit chaque image d'environ 1 ms.

    cargo build --release
    timeout 12 env DKU_CONFIG_DIR=$W/rscfg DKU_DEV_API_KEY=demo HOME=$W DKU_FRAMES=$W/f.tsv \
      DKU_SNAPSHOT=$W/x.png DKU_SNAPSHOT_AFTER=6 DKU_SNAPSHOT_KEYS=3:Ctrl+K target/release/dku native SINISTRES
    python3 tools/compare/frames.py $W/f.tsv 3 3.6

Coordonnées utiles (fenêtre 1400×900, objet sélectionné à l'ouverture) :
« Éditer le code » / « Réglages et données » 1235,828 ; dans le panneau
dataset, segments Données 1042,115 et Comparer 1179,115 ; « + Filtre »
1316,156, « ⋯ » 1361,156 ; dans le menu ⋯ (x 1250) : Colonnes y 220, Tirer
247, Compter 274, Copier 301, Comparer 340.

### Pièges

- Le premier lancement à froid est lent : un clic trop tôt tombe avant que le
  flow ait atterri sur l'objet. Donner ≥ 6 s au premier clic, et relancer une
  fois si l'objet n'est pas sélectionné.
- Si `DKU_SNAPSHOT` n'écrit rien (timeout, `$W/native.log` vide), la session
  graphique est peut-être verrouillée (`loginctl show-session <id> -p
  LockedHint`) : plus aucune image n'est rendue. Vérifier l'heure des PNG, un
  ancien fichier passe pour un résultat.
- `dku` sans argument ouvre un vrai navigateur, et `POST /api/doc/open` lance
  vraiment `xdg-open` : jamais dans une boucle de comparaison. Les scripts
  mettent `HOME=$W`, car `dku serve` écrit dans le HOME (exports, historiques).
- Objets utiles de la démo : SINISTRES/compute_contrats_par_client (plusieurs
  sauvegardes et un bundle, pour Historique) ; SINISTRES/compute_export_bi et
  TARIFICATION/compute_modele_tarif diffèrent entre dev et prod
  (`cmd/dku-demo/drift.go`) ; contrats_enrichis, contrats_par_agence,
  sinistres_scores, portefeuille_tarife ont des schémas différents sur prod.
