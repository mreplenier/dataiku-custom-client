# Plan de migration Go → Rust

Source : le client Go, branche `main` de ce dépôt (671 tests). Cible : la
branche `rust`, qui en part (le premier commit Rust remplace l'arbre Go).
Règle de vérification : logique pure = golden files (testdata/golden, enregistrés
depuis Go) ; serveur HTTP = diff JSON Go vs Rust sur le DSS de démo ; front
natif = captures page / fenêtre comparées (méthode et outils :
`tools/compare/README.md`).
Mis à jour : 2026-11-23. Cocher au fil de l'eau.

## Reprendre ailleurs
1. `git clone git@github.com:mreplenier/dataiku-custom-client.git` puis
   `git switch rust` (ou un worktree : `git worktree add ../dku-rs rust`, pour
   garder `main` — le Go — à côté).
2. `sh tools/compare/setup.sh` : démo Go, venv, build debug.
3. `cargo test` : tout passe (176 + 3 au 2026-11-23). Sur macOS, Rust par
   `brew install rustup` puis `rustup default stable` (cargo dans
   `/opt/homebrew/opt/rustup/bin`).
4. Prochaine étape : vérifier l'isolation (pastille « Isoler », écrite sans
   avoir pu être compilée faute de disque), puis le renommage depuis
   l'inspecteur et l'éditeur (F2, menu contextuel).

## Objectif à garder en tête
Une appli **full native Rust**, pour mieux maîtriser la mémoire et gagner en performance, surtout côté front (plus de WebView ni de JS). Ce n'est donc pas une simple réécriture Go → Rust : chaque étape est l'occasion d'optimiser avec ce que Rust permet. Parité fonctionnelle d'abord, mais sans reproduire par réflexe les choix imposés par Go ou par le web.
Pistes à examiner au fil du portage :
- [ ] Mesurer avant d'optimiser : mémoire (pic, résident) et latence de référence sur Go/web, puis sur Rust, pour des projets de grande taille
- [ ] Moins de copies : `&str`/`Cow`/`Arc<str>` à la place de `String` clonés, structures partagées (`Arc`) pour le graphe de flow, parsing sans allocation intermédiaire (JSON, SQL)
- [ ] Tokens SQL (`sqltext`, `sqllint`, `sqlformat`) en tranches du texte source plutôt qu'en chaînes copiées
- [ ] Layout (Sugiyama, zones, colonnes) : indices entiers et `Vec` contigus au lieu de maps, calcul incrémental ou parallèle (rayon) sur gros flows
- [ ] Appels DSS : concurrence bornée, flux (streaming) pour les lignes de dataset au lieu de tout charger
- [ ] Front natif : plus de sérialisation JSON entre calcul et rendu, rendu du flow et tableaux de données virtualisés (seul le visible est construit), cache de rendu/GPU
- [ ] Arrêter les travaux inutiles : annulation des tâches (drop de futures) quand l'écran change
- [ ] Budget de performance chiffré par écran (démarrage, ouverture d'un flow, défilement d'un dataset, frappe dans l'éditeur) et suivi dans le plan

## Style du code
Approche minimale : le moins de code possible, lisible d'un coup d'œil. Pas de boilerplate incompréhensible (pas de macros maison opaques, de couches d'abstraction ou de génériques sans besoin réel, de traits à une seule implémentation). Pour le front, privilégier le toolkit qui demande le moins de cérémonie. À la relecture, un module doit se comprendre sans connaître le framework. Les règles du dépôt restent : commentaires en anglais, texte d'interface en français.

## 0. Constat
- Rust : ~32 700 lignes, 77 tests (Go : 671) → la couverture de tests est le plus gros écart.
- Front actuel = 46 modules JS (~27 800 lignes, flow.js 5 133, app.js 5 383), copiés tels quels dans `assets/` et servis par `rust-embed`.
- `dku-demo` est un stub (`fn main(){}`) ; pas de fenêtre native (`dku flow` ouvre le navigateur).

## 1. Logique pure (internal/dss, layout, model, doc, config…)
- [x] model, layout (layered, zoned, columns, lanes, text, gorand)
- [x] config, secret, journal, gojson, snowflake
- [x] doc : svg, html, markdown
- [x] dss : build, codesearch, coltrace(+site), completion, create, datadiff, data, datasets, delete, diff, draft, flow, history, listing, projects, recipememo, rowfilter, sampleprofile, scenariodiff, scenariomap, scenarios, schema, scope, script, sqlcols, sqlerror, sqlexpr, sqlformat, sqllint, sqlrules, sqltext, storage, tablesql, timeline, timing, variables, zones
- [x] Fichiers Go sans module Rust homonyme : tous fusionnés (vérifié le 2026-11-17) — collineage→coltrace, elsewhere→create, inferschema/recipeinputs/schemadiff→schema, joberror/metrics→build, sqlformatlayout→sqlformat, sqllintcols/sqllintlist→sqllint, client→dss/mod.rs
- [ ] Porter les tests Go manquants (écart 77 vs 671) : priorité sqllint, scope, coltrace, scenarios, diff, storage, history

## 2. Serveur HTTP (internal/ui → src/ui) — toutes les routes de Go sont portées (2026-11-17)
Routes portées :
- [x] flow, subflow, flow/details, flow/loading, flow/stale, columns, changes, build, job
- [x] dataset, dataset/rename, dataset/data, dataset/count, diff/data
- [x] recipe (lecture/save), settings, schema, inputs, run, rename, format, scope, sql/lint, search/code
- [x] variables, scenarios, scenario (+create, run), console (+run, table)
- [x] projects, instances, session, prefs, page + /static
Routes restantes :
- [x] create, create/draft, dataset/schema (diff Go/Rust ok, écritures rejouées, tests portés)
- [x] delete, delete/plan, zone, zone/plan, zone/move (diff Go/Rust ok, écritures rejouées, tests portés)
- [x] storage, storage/plan (diff Go/Rust ok, écritures rejouées, tests portés)
- [x] diff, diff/dataset, diff/recipe, diff/scenario (diff Go/Rust ok, tests portés ; ignoreRunAs non comparé à Go)
- [x] timing (diff Go/Rust ok, tests portés)
- [x] history, history/diff, history/restore, cache par commit, copie sur disque, tâche du chargement (diff Go/Rust ok sur 684 cas, copie sur disque identique à celle de Go, tests portés)
- [x] column-lineage (diff Go/Rust ok sur 176 cas, tests portés)
- [x] doc/export, doc/open (fichiers identiques octet pour octet à Go, tests portés ; /api/doc/open non essayé sur un vrai fichier)
- [x] settings, settings/test, settings/snowflake-test (diff Go/Rust ok hors environnement — trousseau, chemins —, tests portés ; vide aussi les caches whoami et variables, que Go gardait)
- [x] tour (diff Go/Rust ok, tests portés)
- [x] recipeconflict : déjà porté dans recipe/save (`base`, 409, dernière main lue dans le fil) ; test Go porté en entier (2026-11-17)
- [x] Doublon : `assets/` supprimé, seul `src/ui/assets/` (lu par rust-embed) reste
- [x] Rattrapage : 1 905 lectures sur tous les objets des 4 projets, 671 avec Snowflake (données, comptes, console, run), 55 écritures rejouées (dataset, renommages, recette, entrées, schéma de sortie, variables, scénarios, builds, prefs) — seuls diffèrent les horodatages de la démo et le choix aléatoire de table du Snowflake synthétique (vu des deux côtés)

## 3. Binaires
- [x] dku : flow/ui, serve, init, instances, projects, check, settings, help
- [x] dku : sous-commandes et drapeaux identiques, sorties identiques sur la démo (instances, projects, check, init, help) ; erreurs d'usage en code 2 et dossier du journal en 0700 comme Go ; tests main_test portés. Écart voulu : l'aide n'annonce pas `-browser`/`-chromium` (acceptés, sans effet) tant qu'il n'y a pas de fenêtre native
- [ ] (reporté) dku-demo : DSS synthétique + app (7 998 lignes Go : browse, create, data, datasets, delete, drift, git, history, patrimoine, scenarios, schema, snowflake, sql, timeline, variables, vocabulary)
  - [x] Décidé : pas de portage maintenant. Le binaire Go de la démo reste l'oracle de vérification (il sert les deux serveurs) et le DSS de développement du front natif ; les tests Rust ont déjà leurs faux DSS minimaux. À reprendre seulement quand le dépôt Go sera retiré.
- [ ] Fenêtre : voir §4 (remplace internal/window, 2 068 lignes, pas de purego/cgo)
- [ ] Packaging : dku.desktop, icônes, install-linux.sh, macOS (signature), Windows (ressources .syso, DPI), CI de build multi-plateforme

## 4. Front : du web (JS + WebView) au Rust natif
Situation : le navigateur ne fait que peindre ; la mise en page est déjà calculée côté serveur en coordonnées finales. Cela rend le passage en natif plus simple qu'une réécriture de logique, mais le volume de JS (éditeur de code, flow SVG interactif, tableur de données, palette, complétion) reste énorme.

### 4.1 Décisions à prendre (bloquantes)
- [x] **Toolkit : egui/eframe 0.37 (wgpu)** — tranché le 2026-11-17 par Claude, après recherche et deux prototypes jetables (scratchpad, hors dépôt). Justification :
  - Popularité/maintenance : de loin le plus utilisé des toolkits Rust natifs (≈30 M téléchargements, ~10× iced), sorties régulières, AccessKit intégré (iced 0.14 n'en a pas).
  - Sobriété du code : mode immédiat, l'interface est une fonction de l'état — ni enum `Message`, ni `update`/`view` séparés, ni DSL. Le prototype egui fait 281 lignes contre 305 pour iced à périmètre égal, et se lit sans connaître le framework.
  - Adéquation : la mise en page du flow est déjà calculée côté Rust ; egui la peint directement (`Painter`), avec culling trivial. Fenêtre sans barre de titre : `with_decorations(false)` + `ViewportCommand::StartDrag`/`BeginResize`. Table virtualisée : `egui_extras::TableBuilder::rows` (1 M de lignes, seules les visibles construites).
  - Mesures (PATRIMOINE, 146 nœuds ; mosaïques 4×4 = 2 336 et 8×8 = 9 344 nœuds ; défilement continu 10 s ; Wayland, release) :
    | | egui | iced |
    |---|---|---|
    | Repos (CPU / RSS) | 0 ms/5 s / 79 Mo | 10 ms/5 s / 78 Mo |
    | Flow réel, pan | 58 i/s, CPU 1,5 s | 58 i/s (p99 35 ms), CPU 1,7 s |
    | 2 336 nœuds tous visibles | 33 i/s, pic 87 Mo | 28 i/s, pic 99 Mo |
    | 9 344 nœuds tous visibles | 15 i/s, pic 105 Mo | 15 i/s, pic 139 Mo |
    | Binaire | 18,6 Mo | 26,2 Mo |
  - Limite connue : tessellation CPU de toutes les courbes à chaque image ; au-delà de quelques milliers d'objets visibles, niveau de détail (traits droits, pas de texte sous 5 px — déjà en place) et maillage en cache. Sans objet pour les flows réels (≤ 150 nœuds vus).
  - Écartés : iced (Elm = plus de cérémonie, pas d'AccessKit, plus lent et plus gourmand au prototype) ; GPUI (pas publié proprement sur crates.io, crates de Zed scindées non publiées) ; Slint (DSL, dessin libre limité pour le flow, licence GPL/royalty-free) ; Dioxus natif/Blitz (trop jeune).
- [x] Architecture : l'UI appelle directement `dss`/`layout` en processus (tâches tokio, résultats rendus par canal + `ctx.request_repaint()`), sans HTTP ni JSON entre calcul et rendu. Le serveur `src/ui` reste pendant la transition : il sert de référence pour le diff Go/Rust et à `dku serve`.
- [x] Éditeur de code : widget maison sur le `Painter` d'egui (galleys par ligne, jetons de `sqltext`/`sqllint`), car ni `TextEdit` ni le `text_editor` d'iced n'ont de multi-curseur. Pas de `ropey` au départ : mesurer d'abord sur les plus grosses recettes.
- [x] Prototype jetable du flow + éditeur + table sur 2 toolkits (egui, iced) avant de choisir

### 4.1bis Parité visuelle (exigence utilisateur 2026-11-17 : « aucune régression visuelle »)
- Méthode : capture du web par Chrome headless piloté en CDP (`tools/compare/cdp.py URL OUT.png [JS…]`, viewport 1400×900, toujours cliquer `#fit` avant la capture : la première mise en page headless cadre faux), capture native par `DKU_SNAPSHOT` (`tools/compare/native.sh`), différences recadrées avec Pillow (`$W/venv`) ; mode d'emploi dans `tools/compare/README.md`. Valeurs prises dans app.css / flow.js, jamais inventées.
- Polices : Inter / JetBrains Mono aux graisses CSS via l'axe `wght`, Inter aux tailles optiques 14/24/32 via `opsz` (Chrome règle l'axe à la taille du texte) ; largeurs testées contre Chrome (`theme::tests`). Limite connue : egui ne fait pas de shaping OpenType, donc pas de crénage contextuel (≈ 1 px sur une phrase courte).
- Écart voulu : l'îlot des boutons de fenêtre à droite (présent dans la fenêtre native Go, absent d'un onglet de navigateur), qui décale le groupe de droite.
- [x] Écran flow à l'ouverture : îlots, recherche, compteurs, outils, grille, zones-cartes, liens, rangée du bas (commit 369450e)
- [x] Sélection = lignée : chemin en accent, reste estompé, flow forcé hors carte, atterrissage `P/o` centré sans zoom, pastilles « Lineage · x », « Isoler », « Colonnes » (commit 4054c7f ; 1,4 % de pixels différents, anticrénelage)
- [ ] Vague d'apparition de la lignée (WAVE), animations de caméra, survol des zones, menus contextuels, double-clic
- [x] Morph du siège (motion.js) entre inspecteur et éditeur : ouverture (morph-open), changement de forme (boîte en --ease-morph, ancien contenu qui part, nouveau qui arrive, badge et nom qui voyagent), échange (170 ms), fermeture (seat-close) ; comparé image par image à la page figée par `getAnimations()` à 60/150/250 ms (`DKU_SNAPSHOT_HOLD` : horloge à pas fixe). Écarts : pas de flou (egui n'en a pas) ; le panneau de suppression, peint sur sa propre couche, n'entre pas encore dans le morph
- [x] Transitions --dur des survols (barre de recherche, boutons de l'éditeur, fermeture de l'inspecteur), lint-tip-in, entrée de la feuille « Code non enregistré » (fade-in + rise, sans flou)
- [ ] Transitions --dur des survols ailleurs (îlots, dock, inspecteur hors fermeture, accueil, palette) : encore instantanées
- [x] Inspecteur flottant : badge, nom, propriétés + mesures (details en fond), colonnes, zone, construire, actions (commit 4054c7f)
- [x] Builds : trois modes, armement de « Tout l'amont », note, pastille + liste des builds, cartes en cours d'écriture, toasts, relecture du flow en gardant la sélection (commit 2349dd2 ; vérifié par clics injectés `DKU_SNAPSHOT_CLICKS`)
- [x] « Ouvrir dans DSS » (objet, job)
- [x] Zone : déplacer vers une zone ou une nouvelle zone (vérifié par clics injectés)
- [x] Suppression : panneau (part / casse / orphelins / données), teintes du flow, armement, rangée du bas qui passe à la ligne (1,9 % de pixels différents ; vérifié par clics injectés)
- [ ] Suppression : Maj+clic pour ajouter/retirer des objets (sélection multiple)
- [x] CLAUDE.md commité (8f538b5)
- [ ] Inspecteur : entrées d'une recette, « Modifier » (panneau de zone), réglages, défilement, casse des colonnes (réglage)
- [ ] Liste des builds : « Voir sur le flow » (vue du job), « Ouvrir dans DSS », panneau de détail d'un job
- [x] Couloirs (en-têtes collants) et carte des zones à fort dézoom : PATRIMOINE à 1,9 % de pixels différents
- [x] Accueil fidèle : en-tête animé (lignées en tournée, survol), sous-titre, recherche + flèches/Entrée, invitation à la visite (« Plus tard » branché), Reprendre (prefs `dku.recent.*` partagées avec la page), liste avec avatars, tri retenu (1,9 % de pixels différents)
- [ ] Accueil : « Faire la visite » (tour.js à porter), nom retenu pendant la lecture (`dku.home.seen.*`), fondu d'arrivée
- [x] Thème sombre comparé : flow + lignée + inspecteur, 1,3 % de pixels différents (le texte natif un rien plus appuyé en sombre : lissage)

### 4.2 Étapes (une fois le toolkit choisi)
- [~] Squelette (`src/app`, `dku native [projet[/objet]]`, commit eae2386)
  - [x] Fenêtre sans barre système : déplacer, double-clic, redimensionner par les bords, réduire/agrandir/fermer
  - [x] Thème clair/sombre : réglage « Apparence » au démarrage, bascule retenue dans `ui.json` sous `dku.theme` (partagée avec la page)
  - [x] Polices : Inter + JetBrains Mono en TTF (converties des woff2 de la page, OFL jointes)
  - [x] `DKU_SNAPSHOT=out.png` : la fenêtre écrit sa propre capture (GNOME interdit les captures externes)
  - [ ] Raccourcis (shortcuts.js) : faits Échap, F, Ctrl+R/F5 ; le reste à porter
  - [x] Palette (Ctrl+K, /, îlot) : portées et préfixes, fuzzy.js porté à l'identique (scores vérifiés contre le JS), objets, colonnes, projets, commandes déjà branchées, filtre épinglé + pastille effaçable (2,2 % de pixels différents)
  - [ ] Palette : portées Scénarios et Code, commandes des écrans pas encore portés (à ajouter au fil des portages)
- [x] Couche d'état/appel : `Task` (tokio, résultat repris à l'image suivante, abort au drop) ; le serveur expose `flow` et `projects` en méthodes, les handlers HTTP les enveloppent (diff Go inchangé)
- [~] Accueil : projets d'une instance, choix d'instance, recherche (Entrée ouvre le premier), « il y a … » ; restent récents, tri, places.js, réglages (settings.js)
- [~] Flow : zones, liens de zones, dépendances, cartes, puces de recette, proxys, carte du projet sous 0,26, LOD simple sous 0,22, zoom/pan/pincement, sélection + inspecteur minimal, atterrissage sur un objet, relecture Ctrl+R ; restent couloirs (lanes), fond à points, animations (motion.js), chargement/périmé (loading.js, stale.js), lignée, recherche, builds
- [~] Panneau dataset (src/app/dataset.rs) : siège avec morph depuis l'inspecteur (« Réglages et données »), vue Réglages — Identité (Renommer, qui relit le flow et garde la sélection), Stockage (champs du serveur, deux par ligne sauf les larges, note du dataset managé), Description et tags (form.rs, partagé avec les réglages de recette), Colonnes (liste de 210 px qui défile seule) — Enregistrer, états À jour/Modifié/Enregistré/Renommé, lecture seule ; `Server::dataset`, `save_dataset`, `rename_dataset` en processus, routes inchangées en forme ; comparé à la page (±1–2 px), enregistrement et renommage essayés sur la démo ; vue Historique (history.rs, kind dataset, sans Restaurer) et fondu de 170 ms entre vues, pied sans bouton hors réglages, comparés à la page ; vue Données (src/app/datarows.rs) : lecture à la demande gardée par spécification, chargement et squelette « table », erreur, filtres depuis les menus de colonne (fréquences, vide) et de cellule (=, ≠, ≥, ≤, vide, commence par), tri par la base sur tout le dataset quand elle peut être interrogée, colonne masquée, pastilles × et « Tout retirer », avertissements filtre ignoré / repli sur DSS, « Requête envoyée à … » / « Paramètres envoyés à DSS », note de source au pied ; `Server::dataset_rows` en processus ; comparée à la page ; onglets de l'en-tête au gap de la grille (8 px, éditeur aussi) ; outils de l'en-tête : Chercher, + Filtre (formulaire à listes kit::select, valeur retirée pour « est vide », Échap), ⋯ (colonnes affichées en grille de cases, tirage armé, compter via `Server::dataset_count`, copier en TSV), « Autre filtre sur cette colonne… », comparés à la page ; en-tête de l'échantillon à 34 px bordure comprise ; comparer les données (src/app/datadiff.rs : une instance ou la liste, clé et sa liste, ← Lignes, cellules modifiées à deux valeurs, lignes d'un seul côté, légende, notes ; `Server::data_diff`), comparé à la page, clé changée essayée ; colonne épinglée (collante après les numéros, comparée à la page défilée ; DKU_SNAPSHOT_WHEEL) ; reste dans Données : les suggestions de valeurs du filtre (datalist) ; vue Comparer (src/app/schemadiff.rs : segment nommé d'après l'instance, relu après enregistrement ou renommage, lignes du diff de code, déplacée, type → type, type ou adresse différents au-dessus ; comparée à la page sur quatre datasets — seule différence : la flèche → que la page prend dans une police système, hors de la plage unicode de son JetBrains Mono) ; actions de schéma portées (renderSchemaActions, previewSchema, replaceSchema, declareSchema : « Lire le schéma depuis la table » / « Relire depuis la table », comparaison dans la liste même — teintes et marques +/−/~, nom barré, « déplacée », type d'avant → type de la table —, « Remplacer le schéma » armé et Annuler, états Lecture de la table… / À remplacer / Remplacement… / Schéma remplacé / Schéma déclaré, seconde pression ramenée en vue ; `Server::preview_dataset_schema` et `Server::write_dataset_schema` en processus, route inchangée, réponses Go/Rust identiques ; comparé à la page sur ref_agences, remplacement essayé sur la démo ; écarts : la page cache 7 px du bouton après scrollIntoView, parce que la note grandit le pied après le défilement — le natif le montre entier ; la page referme le panneau au rechargement du flow qui suit une écriture (Enregistrer aussi), le natif le garde ouvert comme pour Enregistrer ; la déclaration d'un dataset sans colonnes n'a pas pu être vue, la démo n'en a pas) ; suggestions des datalist portées (kit::suggest : connexion du stockage, valeurs fréquentes du filtre de Données tirées des profils ; ▾ de Chrome au survol et au focus, liste filtrée à la frappe, ↑/↓, Entrée, Échap qui ne ferme que la liste) — le popup de Chrome n'apparaît pas dans une capture headless, la liste native est donc le `kit::menu` de l'appli (194 px au moins, sans défilement) quand Chrome prend la largeur du champ ; nom renommable dans le titre porté (rename.js : fond --bg-hover au survol, curseur texte, clic ou F2 pour le champ, Entrée renomme, Échap ou un clic ailleurs abandonnent ; note « … Les recipes qui le lisent ont suivi. ») — écarts : pas d'info-bulle « Cliquer pour renommer (F2) » (aucun title= n'est porté), le champ fait 24 px comme `.inline-rename` le veut alors que la page l'affiche à 29 px (`.input`, plus bas dans app.css, l'emporte) et décale la rangée des vues de 5 px ; F2 ne renomme encore que depuis ce panneau (inspecteur, éditeur, menu contextuel « Renommer… » pas portés)
- [~] Éditeur de recette (commit 1833824) : panneau, coloration (highlight.js porté + tests), champ de code maison (saisie, sélection, souris, presse-papier, annuler/refaire, défilement, gouttière), Ctrl+S avec conflit, Formater ; lint fait (marques, gouttière, carte ; ligatures de JetBrains Mono retirées comme sur la page) ; complétion faite (complete.js : colonnes, tables, alias, CTE, variables) ; demande avant de quitter un code non enregistré faite ; codekeys.js porté (paires fermées, enjambées, supprimées par deux, sélection entourée, crochet fermant ramené sous son ouvrant, Entrée à la profondeur des crochets, Tab/Maj+Tab sur bloc, Ctrl+flèche et Ctrl+Retour arrière par mots comme wordEdge, casse Ctrl+Maj+U/L et Alt+U/L ; tests) ; recherche portée (find.js : Ctrl+F/H, options Aa/ab/.* partagées, F3, remplacer un/tout en une étape d'annulation, $1/$<nom>/$&/$$ ; regex du crate `regex`, donc sans look-around ni références arrière ; Alt+Entrée attend le multi-curseur ; barre à ±2 px de la page) ; écart connu antérieur : texte des onglets et du code 1–2 px plus bas que la page ; multi-curseur porté (multicaret.js : Alt+clic, Alt+Maj+flèche, Alt+Maj+glisser en colonne, Ctrl+D, Alt+Entrée de la recherche ; frappe, effacement, Entrée, Tab, déplacements, copier/couper/coller par ligne, une étape d'annulation ; clignotement mc-blink commun qui repart à chaque changement ; complétion en pause ; comparé à la page sur Ctrl+D ×3 — composition des touches mortes non portée, egui la livre en texte) ; défilement horizontal borné à la ligne la plus large comme le `scrollWidth` d'un textarea (il ne l'était pas) ; restent vue Réglages portée (nom + Renommer avec enregistrement préalable du code, description et tags enregistrés par le pied, pastille et note comme editor.js, fondu de 170 ms entre vues, poignée resize du textarea au pixel ; comparée à la page, enregistrement et renommage essayés sur la démo — `Server::recipe_settings` et `Server::rename_recipe` appelés en processus, handlers inchangés) ; pied d'éditeur aux règles de la page (Formater sql/hive/impala modifiable, Exécuter sql_query, Colonnes toujours) ; vue Historique portée (history.js dans src/app/history.rs, réutilisable par le panneau dataset : liste des sauvegardes et bundles intercalés, hauteur de liste calculée comme le flex de la page, Cette sauvegarde / Depuis cette version / depuis le bundle, diff à deux gouttières collantes, Restaurer avec armement 6 s si le code n'est pas enregistré, squelette chatoyant ; `object_history`, `history_diff`, `restore_version` appelés en processus, routes inchangées ; comparée à la page sur 6 états ; le code du patch reste en JetBrains Mono quand la page tombe sur le `monospace` du système via `<code>`) ; note du pied qui passe à la ligne comme la page ; bordure d'Exécuter retirée (transparente sur la page) ; vue Comparer portée (src/app/compare.rs : bande « Numéros de ligne », lignes de chaque côté colorées dans leur propre langage, tab-size 4 comme `.editor-code`, code non enregistré enregistré avant la lecture, relue en silence après chaque enregistrement, réponse gardée tant que le texte n'a pas changé, abandonnée au renommage ; le bouton prend le nom de l'instance ; `dss::diff::compare_recipe` appelé en processus ; comparée à la page sur 3 états — le menu « Comparer ce code à » pour plusieurs instances n'a pas pu l'être, la démo n'en a qu'une autre) ; Exécuter porté (src/app/run.rs + src/app/sample.rs : runner.js — enregistrement préalable, armement 6 s « Exécuter en entier » / « Exécuter et écrire », écritures acceptées gardées — runresult.js — lignes, choix d'instruction, écritures annoncées, requête non limitable, erreur avec « Voir dans le code » et marques dans le code, avertissement « il a changé depuis », « Requête envoyée » dépliable — feuille sous le code à 42 %, montée/descente sur --dur-morph, poignée tirée retenue sous dku.runDockH, double-clic pour revenir, Échap la ferme d'abord, bouton « Résultat » quand elle est fermée, Ctrl+Entrée ; tableau : profils (histogramme, barre des fréquences, chiffres tabulaires), en-tête et numéros collants, défilement deux sens, casse des noms (sqlNames) ; `Server::run_recipe` appelé en processus, routes inchangées en forme ; comparé à la page sur résultat et erreur ; menus de colonne (tri des lignes lues, ✓, ordre de lecture) et de cellule (copier la valeur ou le début affiché, voir la ligne en fiche) sur un `kit::menu` commun (aussi « Comparer ce code à »), fiche d'une ligne (← Tableau, ↑/↓ et j/k, Copier en JSON comme JSON.stringify), note du pied « Copié : … » ; comparés à la page ; résultat à côté du code (--sheet-side et --sheet-open animés chacun sur --dur-morph, un seul calcul pour les deux formes, panneau élargi jusqu'à min(86 %, 1180), poignée verticale retenue sous dku.runDockW, choix sous dku.runLayout ; comparé à la page à mi-course et à l'arrivée) ; marques du lint et d'un refus déplacées par la frappe comme `shift` de lint.js (elles s'effaçaient à chaque touche jusqu'à la relecture) ; choix d'instruction comparé à la page (deux instructions enregistrées par la page) ; textes qui passent à la ligne avec le `letter-spacing: -0.006em` du body (kit::TRACK) et la ponctuation haute française tenue à son mot (kit::unbreakable), coupures identiques à la page ; pas encore vues : les deux questions armées — la démo n'a ni base qu'on ne sait limiter ni lecture directe pour les écritures) ; Garder à côté porté (src/app/reference.rs, reference.js : recette en lecture seule contre le bord gauche du siège, bord qui glisse sur --dur quand le siège change, largeur 34 % / 520 / 280, entrée morph-open sans le flou, nom coupé après _ . - / et en-tête rétréci comme le flex de la page, Relire, Éditer qui échange avec l'éditeur — question sur le code non enregistré d'abord —, Maj+E, recherche, « lue à … · lecture seule » et le projet d'origine ; le flow garde le canevas libre de sa largeur ; comparé à la page ; pas encore : poignée pour l'élargir, dku.ref) ; Colonnes ouvre l'écran de lignage (ci-dessous)
- [~] Colonnes / lineage (columns.js, src/app/columns.rs) : `Server::column_lineage` en processus, route inchangée ; départ comme columnsStart (dataset demandé, sélectionné, ou la sortie de la recette de l'éditeur, avec les toasts), morph depuis les cartes du flow sur sa caméra (560 ms, easeInOut, le flow qui s'efface, les lignes qui s'ouvrent), vague des liens couche par couche (280 ms), traînée d'une ligne au survol et au clic, en-tête d'une autre table qui recentre (morph entre deux lignages), molette, glisser, double-clic et F pour cadrer, couloirs, Σ/ƒ/≈, impasses et origines, bouts vers les recettes non lues, pastille « Colonnes · … ×», Échap et Maj+L pour revenir ; cadrage comparé à la page (80 %, ±1 px) ; carte au survol d'une ligne (showColCard : d'où elle vient, copiée/renommée/calculée, l'expression, où la lecture s'arrête, ce qu'elle alimente) et bouton « N impasses » / « Lineage coupé » avec sa liste « Où la lecture s'arrête » (Fermer, Échap, une entrée centre sa ligne et l'allume) comparés à la page (coupures identiques, liste 2–3 px plus courte au total) ; ouverte aussi depuis la pastille « Colonnes » du dock (inspecteur masqué, sélection gardée) ; la pastille « Isoler » du dock reste inerte (isolation pas encore portée)
- [~] Scénarios (scenario.js, scenarios.js) et variables (variables.js) — src/app/scenarios.rs ; `Server::scenarios`, `Server::scenario`, `Server::run_scenario` en processus, routes inchangées en forme (compare.py : Go et Rust identiques sur les cinq projets, dev et prod, erreurs, lancement sur les deux instances). Fait : liste lue juste après le flow et partagée (panneau, siège, palette), îlot « Scénarios » qui devient la liste (morphPop : boîte en --ease-morph, image de l'îlot qui part en 0,15, liste qui arrive en 0,5 après 0,2, retour en cubic-bezier(0.25,1,0.5,1)), titre, Liste/Carte, Fermer, résumé, « n objet(s) qu'aucun scénario actif ne construit » qui allume les orphelins, « Sous réserve de » et illisibles, lignes (point, nom, compte, déclencheur · constructions), Peindre/Arrêter la couverture (teinte verte/ambre des cartes, légende du dock remplacée), pression ailleurs, A, Échap ; un clic ouvre le scénario au siège (386 px, morph depuis l'inspecteur, fondu entre deux scénarios) et l'allume sur le flow (pastille « Scénario … · n objets » effaçable, toast pour ce qui est dans un autre projet, cadrage) ; siège : badge, Scénario/Historique/Comparer, ×, état et id, Quand, rail des étapes (pastilles accent/ambre, étiquettes, étape désactivée à 0,55, raison illisible, clic sur l'étape ou une puce qui allume, puce de scénario qui le suit avec « ← nom · n niveaux » pour revenir), Dépendances (Lancé par, Déclenché par … via, Surveille, Déclenche, Introuvable), six dernières exécutions, note, Lancer (Lancement… / Lancé, note de l'instance, erreur), Ouvrir dans DSS ; palette `*` et « Scénarios du projet ». Comparé à la page sur la liste, ALERTE_KPI et BUILD_NOCTURNE avec couverture (±1 px ; panneau 1 px plus à gauche, comme l'îlot de l'instance ; cadrage à 32 % contre 33 % ; tirets des puces en 3/3, ceux de Chrome un peu plus longs) ; l'animation de l'îlot vue à mi-course, pas comparée image par image (les View Transitions ne se figent pas fidèlement). Restent, dits par un toast plutôt qu'inertes : la Carte (scenario map, panneau et bouton des dépendances), Nouveau… (copie d'un scénario, `/api/scenario/create`), le code d'une étape ou du script (éditeur, Ctrl+S), Historique et Comparer du siège ; écarts : allumer désélectionne l'objet du flow (la page garde l'inspecteur dessus), un clic sur le fond du canevas garde le scénario ouvert ; variables.js pas commencé
- [ ] Console SQL (sqlconsole.js, runner.js, runresult.js)
- [ ] Historique, diff, changements, timing, stockage, suppression, renommage, création (history.js, diff.js, changes.js, timing.js, storage.js, remove.js, rename.js, compose.js)
- [ ] Documentation intégrée / export (docs.js) et visite guidée (tour.js)
- [ ] Contrat fenêtre (window.js, `window.dkuHost` de window/frame.go) : barre de titre perso, fermeture, serveur arrêté à la fermeture
- [ ] Accessibilité, DPI, IME, copier-coller, glisser-déposer : vérifier sur les 3 OS

### 4.3 Fin de partie
- [ ] Supprimer `assets/` (1,4 Mo de JS/CSS/fonts), `rust-embed`, `axum`/`hyper` si plus de serveur
- [ ] Garder `dku serve` ? (utile en test/CI) — décider
- [ ] Retirer le mode navigateur de `dku flow` (`--browser`, `--chromium`)

## 5. Ordre proposé
1. §1 reliquat + tests (peu risqué, nourrit tout le reste)
2. §3 dku-demo (outil de vérification)
3. §2 routes restantes avec diff Go/Rust à chaque lot
4. §4.1 décisions + prototypes (peut démarrer en parallèle dès que §2 est avancé)
5. §4.2 front natif, écran par écran, en gardant le web fonctionnel jusqu'à parité
6. §3 packaging, puis §4.3 nettoyage ; Go gelé puis archivé
