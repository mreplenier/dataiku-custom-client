# Travailler sur ce dépôt

`dku` est un **client de remplacement** pour l'interface web de Dataiku DSS, pas
un visualiseur branché sur l'API. Quand un choix de conception est ouvert, prendre
celui qui sert cette ambition plutôt que le plus petit changement, et le mener
jusqu'au bout — layout, rendu, tests, documentation — plutôt que d'empiler des
options.

Le pari technique : **tout le calcul se fait en Go, le navigateur ne fait que
peindre.** La mise en page du flow est calculée côté serveur et envoyée en
coordonnées finales ; le front est du JavaScript natif embarqué par `go:embed`,
sans framework ni bundler. Toute nouvelle fonctionnalité suit ce partage : ce qui
demande des données ou de la logique se calcule en Go et arrive prêt à afficher.

## Commandes

```sh
go build -o dku ./cmd/dku          # le client ; ./dku ouvre la fenêtre
./dku serve                        # le serveur local seul, sans fenêtre
./dku check                        # vérifie l'accès API et les droits

go test ./...                      # toute la suite
go test ./internal/ui -run TestAnEmptyUpdateIsRefused -v    # un seul test
go test ./internal/dss -run 'TestA.*Step' -v                # une expression

# Les sondes en lecture seule contre une vraie instance. Elles ne s'exécutent
# que si on leur donne un projet, donc `go test ./...` ne les déclenche jamais.
PROBE_PROJECT=MON_PROJET PROBE_INSTANCE=dev go test ./internal/dss -run ZZProbe -v
```

**Il n'y a pas d'outillage JavaScript** : pas de `package.json`, pas de bundler,
pas de linter front, et rien ne garantit que `node` soit installé. Une erreur de
syntaxe dans un module ES se constate en chargeant la page dans Chrome headless —
un module qui ne parse pas n'exécute rien, et la sonde le dit tout de suite.

## Où vit quoi

- `cmd/dku` — la ligne de commande. Le reste du paquet est du spécifique Windows
  (DPI, console).
- `internal/window` — ce qui met l'interface à l'écran : la fenêtre native sans
  barre de titre (GTK 4 + WebKitGTK 6, WebView2, NSWindow + WKWebView), la
  fenêtre Chromium, l'onglet du navigateur. `frame.go` est le seul contrat
  entre la page et les trois hôtes : le script injecté (`window.dkuHost`), les
  messages, la règle de fermeture. Les deux seules dépendances externes du
  dépôt y vivent : `go-webview2`, et `purego`, qui ouvre GTK et AppKit sans cgo.
- `cmd/dku-demo` — un DSS synthétique **et** l'application, dans un seul binaire.
  Voir « Vérifier sans instance DSS ».
- `internal/dss` — le client DSS et **toute la lecture** : flow, schémas,
  scénarios, comparaisons, durées, recherche de code,
  linter SQL (`sqllint.go`, sur les jetons et non sur le texte brut).
  Les fonctions qui interprètent sont séparées de celles qui vont chercher
  (`ReadScenario` à côté de `ScenarioDef`), pour qu'elles se testent sans
  instance — c'est pour ça que ce paquet a le plus de tests.
- `internal/model` — le graphe de flow, la structure que la mise en page consomme.
- `internal/layout` — Sugiyama par couches (`layered.go`) et partition en bandes
  par zone (`zoned.go`), et le lineage des colonnes (`columns.go` : tables,
  lignes, fils de ligne à ligne). Sort des **coordonnées finales**.
- `internal/doc` — la documentation exportée : le flow en SVG, dessiné depuis
  les coordonnées de la mise en page comme `flow.js` le peint (`svg.go`), un
  `Document` construit une fois (`document.go`) et rendu en page HTML autonome
  ou en Markdown. Le serveur écrit les fichiers (`ui/docexport.go`) : aucune
  des trois fenêtres natives n'accepte un téléchargement.
- `internal/ui` — le serveur HTTP, `//go:embed assets`, un handler par route
  `/api/…`. C'est ici que le round-trip se joue : les handlers relisent avant
  d'écrire.
- `internal/snowflake` — la lecture directe dans Snowflake, par son API SQL
  (`net/http` seul), branchée sous `queryRows` du client DSS.
- `internal/config`, `internal/secret` — les instances et les clés d'API (DPAPI
  sous Windows, fichier ailleurs).
- `internal/ui/assets` — des modules ES natifs. `app.js` est la coquille et tient
  l'état ; `flow.js` possède le canvas ; `columns.js` le lineage des colonnes,
  sur un canvas à lui posé par-dessus (ses cartes s'ouvrent en tables depuis
  celles du flow) ; ensuite **un module par panneau**
  (`editor`, `dataset` et `datarows` (son volet Données), `sqlconsole` (la console SQL, un panneau du bas), `compose`, `remove`, `storage`, `multi`, `zone`, `diff`, `changes`, `timing`,
  `scenarios` et `scenario`, `variables`, `docs` (l'export de la documentation), `palette`, `home`, `settings`) plus dix-huit transverses : `tour` (la visite guidée : une carte et un anneau posés sur ce dont parle l'étape ; les étapes et leurs exemples viennent de `ui/tour.go`), `sample` (le tableau de lignes, pour l'aperçu d'un dataset comme
  pour le résultat d'une requête), `runresult` et `runner` (ce qu'une exécution répond, et le bouton qui s'arme
  avant d'envoyer — l'éditeur et la console les partagent), `sheet` (une feuille dont on tire la hauteur), `codefield`
  (le champ de code coloré, numéroté), `fuzzy` (le classement flou, partagé par la palette et la complétion), `lint` (les marques du linter SQL
  dans le code — soulignement, numéro de ligne, carte au survol —, qui dessine
  des plages que `dss/sqllint.go` a calculées), `rename` (le nom en haut d'un panneau — inspecteur, éditeur, réglages
  d'un dataset — qui se change en champ ; seul `Entrée` renomme), `history` (l'historique Git d'un objet, logé
  dans l'éditeur comme dans le panneau dataset), `slot`
  (la largeur du panneau de droite), `dismiss` (fermer en cliquant ailleurs),
  `motion` (l'emplacement de droite est un seul panneau qui change de forme :
  tout geste qui change ce qu'il montre passe par `morph()`), `loading` (la
  pastille des lectures en fond, à côté du zoom), `stale` (la pastille qui dit que d'autres
  ont travaillé dans le projet depuis la lecture du flow), `window` (les
  boutons de la fenêtre native, son déplacement depuis la barre, les liens
  envoyés au navigateur — rien du tout dans un onglet), `places` (le retour arrière :
  l'historique du navigateur porte les étapes — un projet, un objet, l'accueil) et `api` (le jeton de session et la
  forme des erreurs, en un seul endroit).

## La règle qui prime sur les autres : le round-trip

**Tout ce qu'on écrit dans DSS est ce qu'une lecture correspondante a rendu, avec
seulement les champs modifiés remplacés.** Jamais un corps construit depuis une
structure Go.

Les réponses de DSS portent des champs que la référence ne documente pas et qui
changent d'une version à l'autre ; une écriture bâtie sur une structure de six
champs supprime silencieusement le reste. C'est pour ça que les définitions de
dataset et les recipes sont manipulées en `map[string]any`.

Corollaire pour la **création** : une définition de dataset neuve est la **copie**
d'une définition qui marche déjà sur la connexion visée, avec l'identité,
l'historique et les données retirés — jamais un littéral. Quand il n'y a rien à
copier, refuser et le dire, plutôt que de poster une définition inventée.

Corollaire pour la **suppression, les zones et le stockage d'une sélection** : on propose un *plan* lisible
avant d'agir, et l'exécution ne fait que ce que le plan a nommé.

## L'autre règle : ne jamais deviner

Plusieurs fonctionnalités d'ici répondent à partir d'une lecture imparfaite — le
SQL d'une recipe, ce que DSS considère comme périmé, ce que deux listings peuvent
dire de la différence entre deux instances. Chaque fois, la même règle :

**Ce qui n'a pas pu être lu est dit, à l'endroit où ça s'est arrêté.** Une trace
de colonne qui signale « colonne sans préfixe dans une jointure de deux tables :
impossible de trancher » est utile. Une trace qui choisit une des deux est pire
que pas de trace, parce qu'elle sera crue.

En pratique : une estimation porte un `≈`, une colonne calculée est marquée comme
telle plutôt que présentée comme un renommage, une création sans modèle à copier
refuse au lieu d'inventer une définition, et toute impasse a son propre affichage
qui n'est jamais replié. Le code le dit aussi — `Lost`, `Reason`, `Note`,
`Partial` existent dans les réponses pour ça.

## Vérifier sans instance DSS

`cmd/dku-demo` sert un DSS synthétique complet : quatre projets de formes
différentes (PATRIMOINE, cinquante-huit zones de cinq couleurs, pour la vue macro et le rang qui se replie en grille), des recipes SQL réelles, des builds qui progressent. Il **mute pour
de vrai** — création, suppression, changement de zone font grandir ou rétrécir le
flow — donc toute fonctionnalité d'écriture doit y être vérifiable de bout en
bout, et le démo doit apprendre le nouvel endpoint en même temps que le client.

```sh
go build -o /tmp/demo ./cmd/dku-demo && /tmp/demo -port 7799
/tmp/demo -port 7799 -states=false   # une instance qui ne rend pas l'état de build
/tmp/demo -port 7799 -zones=false    # une instance sans zones de flow
/tmp/demo -port 7799 -filters=false  # une instance qui ignore filter et sampling des lignes
/tmp/demo -port 7799 -scale 40 -latency 100ms   # un gros projet, à la vitesse d'une vraie
/tmp/demo -port 7799 -snowflake      # snowflake_prod lu par une API SQL Snowflake synthétique
/tmp/demo -port 7799 -window '#project=SINISTRES'   # dans la fenêtre native du client
```

La fenêtre native se regarde sans toucher au bureau dans un mutter isolé
(`mutter --headless --wayland --virtual-monitor`) : sa session D-Bus expose
ScreenCast, pour les captures, et RemoteDesktop, pour la souris et le clavier.
Mutter ignore les mouvements absolus tant qu'aucun consommateur n'a ouvert le
flux une première fois. Côté Windows et macOS, la moitié page du contrat se
vérifie dans Chrome headless avec un faux `dkuHost` injecté par CDP.

Le démo garde sa configuration dans un répertoire temporaire (`DKU_CONFIG_DIR`) :
enregistrer les réglages y est sans risque pour la vraie configuration. Pour
interroger une vraie instance, `./dku` (ou les sondes `ZZProbe`) s'en sert en
**lecture seule** — jamais d'écriture contre elle depuis une session de travail.

Ces drapeaux servent une instance **plus pauvre** que la normale, et c'est
ce que sont les vraies : sur celle qui a été sondée, le graphe de flow ne porte
aucun état et les trois endpoints qui pourraient le rendre répondent 404. Une
fonctionnalité qui lit quelque chose doit être regardée dans les deux cas.

Le démo répond en microsecondes, et une file d'attente qui ne coûte rien ici
coûte des secondes là-bas. Tout ce qui lit plus d'une fois — un prefetch, une
lecture par objet — se mesure avec `-latency` et `-scale`, sinon on ne voit rien.

L'interface se regarde en Chrome headless (`--screenshot`, `--dump-dom`), et le
démo expose `/drive` pour la piloter :

```
/drive?theme=dark&project=RISQUE
      &clicks=<sel>|<sel>     clique chaque sélecteur, 600 ms d'écart
      &type=<texte>           écrit dans la palette, ou dans &into=<id>
      &press=Enter|Escape     une touche nommée, à ce qui a le focus
      &keys=eb                des lettres, au document (raccourcis)
      &x=&y=&late=1           un clic sur le canvas, avant ou après le reste
      &probe=<js>             s'exécute en dernier avec (w, d), et ce qu'il
                              rend s'écrit dans <pre id="probe">
```

**Ne jamais annoncer un correctif d'UI sans l'avoir mesuré** — une sonde jetable,
avant / après. Deux pièges qui ont chacun coûté un aller-retour :

- **`getBoundingClientRect` rend le rectangle *transformé*.** Les panneaux
  s'ouvrent sur une animation qui part de `scale(0.99)` : mesuré là, tout revient
  1 % trop petit, ce qui suffit à couper des libellés. C'est `offsetWidth` qui
  donne la taille de mise en page.
- **Une erreur de syntaxe dans un module ES donne une page blanche silencieuse.**
  La barre du haut se dessine — c'est du HTML statique — et plus rien n'est
  câblé ; une sonde qui installe son écouteur `error` après coup ne voit rien,
  parce que le module a déjà échoué. Symptôme : le sélecteur d'instance vide et
  une capture de 12 ko. Le piège classique ici est une `function` déclarée au
  milieu d'un corps de classe.
- **Chrome headless ne termine pas les View Transitions.** Tout ce qui passe par
  `morph()` (ouvrir l'éditeur, les réglages, les variables…) reste figé sur un
  canvas noir et le panneau ne s'ouvre jamais. Lancer Chrome avec
  `--force-prefers-reduced-motion` : `morph()` devient alors un appel direct.
  Pour regarder une transition *en cours* (le balayage du thème), piloter
  Chrome par CDP (`--headless=new --remote-debugging-port`, `Page.captureScreenshot`) :
  là, elles se terminent, et `Animation.setPlaybackRate` à 0,1 les ralentit
  assez pour capturer leur milieu.
- **Un `probe` asynchrone doit écrire lui-même dans `#probe`** (la valeur rendue
  est stringifiée telle quelle, donc une promesse ne dit rien). Pour mesurer ce
  qui arrive après une requête : `setTimeout(() => { document.getElementById(
  "probe").textContent = … }, 2000)`.
- **Le coût d'un dessin canvas dépend du moteur, et rAF ne le dit pas.** Chrome
  triangule sur CPU tout trait de plus d'un pixel et floute chaque ombre dans
  une passe GPU à elle ; Gecko, lui, retombe en logiciel — et y reste — devant
  un dégradé tourné ou un gros chemin ombré. Un rAF à 60 cachait 40 images
  affichées : se mesure dans un Chrome fenêtré (images présentées, thread GPU)
  **et** dans Zen, avant / après, sur SPIDER.

## Conventions de langue

- Code, noms d'identifiants, commentaires, messages de commit : **anglais**.
- Textes d'interface, documentation, messages d'erreur montrés à l'utilisateur :
  **français**.

Les commentaires expliquent *pourquoi*, pas *quoi* : la contrainte, le piège, la
raison du choix. Un commentaire qui paraphrase la ligne suivante n'a pas sa place.

Écart connu : `scenario.js`, `scenarios.js` et une partie d'`app.js` ont des
commentaires en français. C'est une dérive, pas un précédent — le nouveau code
suit la règle.

## Interface : le thème Linear est acquis

Le système de tokens en tête de `internal/ui/assets/app.css` — fond sombre
neutre à légère dominante bleue, bordures fines, accent violet, Inter +
JetBrains Mono, une seule durée d'animation — est un choix arrêté.

Les cinq fonds sont une **échelle** et pas cinq couleurs : en sombre, chaque
barreau est environ quatre points de L* au-dessus du précédent (le premier,
canvas → panneau, un peu plus), et c'est ce pas constant qui fait qu'un panneau
se lit *au-dessus* du canvas plutôt que comme une autre nuance de celui-ci. Le
pas se mesure en L*, pas en hexadécimal. Toucher un barreau veut dire toucher
les cinq, et vérifier ensuite que `--text-faint` tient toujours ses 3,2:1 sur
`--bg-elevated`, là où il est le plus dur à lire (le sous-titre d'une carte) —
un fond relevé coûte du contraste à tout ce qui est posé dessus. Toute UI nouvelle réutilise les primitives
existantes (`.btn`, `.input`, `.field`, `.badge`, `.editor-*`, `.seg`) et passe
par les tokens, jamais par des valeurs littérales. Les deux thèmes doivent
continuer à marcher sans règle dupliquée.

Quatre pièges qui ont chacun coûté un aller-retour :

- **Une règle écrite pour un contexte fuit dans un autre.** C'est de loin la
  cause la plus fréquente ici, et elle ne se limite pas au CSS : `.kbd-hint` en
  `position: absolute` (pensé pour le champ de recherche) sortait du flux dans le
  menu ; `.field + .field { margin-top }` désalignait les grilles ; et la règle
  « la molette ferme le menu contextuel » recopiée sur un panneau qui, lui, a sa
  propre barre de défilement le fermait au moment précis où on le lisait. Avant
  d'ajouter une section ou de recopier un comportement, lire ce que font ses
  voisines immédiates et **copier leur modèle de boîte** plutôt qu'inventer un
  espacement — dans l'inspecteur, `.build` est la référence — et se demander ce
  que la règle recopiée supposait de son contexte d'origine.
- **`--warn` et `--node-recipe` sont la même couleur.** Une bordure ambre sur une
  puce de recipe ne dit rien ; c'est le fond de la carte qui porte la marque.
- **Une colonne flex qui manque de place rétrécit ses enfants**, sauf ceux qui
  refusent explicitement. Tout ce qui est dans un menu porte `flex: 0 0 auto`.
- **`word-break: break-all` coupe au milieu d'un mot.** Les noms d'une vraie
  instance font quarante caractères sans espace — `NUMERO_DOSSIER_ETABLISSEMENT_
  REFERENT` — et ça donnait `…REFEREN` puis `T` seul sur la ligne suivante.
  Un identifiant se rend par `softBreak()` d'`api.js`, qui pose un `<wbr>` après
  chaque séparateur ; le CSS n'a plus qu'`overflow-wrap: break-word` en dernier
  recours.

Quatre règles d'interaction :

- **Le menu contextuel reste court et ne défile jamais.** Une entrée par action,
  jamais une liste de longueur variable : quand il faut choisir parmi N, mettre
  une entrée qui pointe vers le contrôle. Repère : 14 entrées ≈ 450 px, ça tient.
- **Ce qui est destructeur ou coûteux s'arme au lieu de partir.** Le premier appui
  écrit ce qui va se passer, le second le fait, l'armement retombe. C'est le cas
  du rebuild complet et de la suppression.
- **Le graphe n'a qu'un premier plan.** Le lineage, un filtre, une comparaison,
  la couverture d'un scénario, un build en cours passent tous par les canaux de
  `flow.js` (`setMatches`, `setDiff`, `setCoverage`, `setJobStates`, …) et un seul
  peut posséder l'ensemble allumé à la fois. La pastille du bas, dans la rangée du zoom, dit lequel. Une
  fonctionnalité qui veut allumer des objets réutilise un canal ; elle n'en
  invente pas un qui se superposerait.
- **Les panneaux flottent par-dessus le canvas, ils ne le poussent pas.** Trois
  conséquences, qu'on redécouvre sinon à ses dépens. Leur largeur est gratuite à
  changer — c'est `--slot-w`, tirée par `slot.js`. Le cadrage (`fit`, `centerOn`,
  `zoomToMatches`) travaille sur `usableW` et jamais sur `viewW`, sinon il pose
  l'objet derrière le panneau qu'on vient d'ouvrir pour le voir. Et fermer en
  cliquant ailleurs (`dismiss.js`) ne vaut que pour ce qui se consulte — les
  listes de la barre du haut : une pression n'importe où. Aucun panneau de droite
  ne se ferme sur un clic dans le canvas (éditeur, réglages d'un dataset,
  variables, documentation, détail d'un build) : ce clic sert à chercher l'objet
  qu'on compare, et seul l'inspecteur suit la sélection.

## Endpoints DSS

Plusieurs endpoints utilisés ici sont appelés par le client Python de Dataiku mais
**absents de la référence REST publiée** : graphe de flow, zones de flow, réglages
de projet, mise à jour du schéma de sortie, renommage de dataset, création de
recipe, items de zone. Leur forme peut changer d'une version à l'autre — d'où les
charges utiles renvoyées telles quelles, et les sondes en lecture de
`internal/dss/zzprobe_test.go` pour vérifier ce qu'une vraie instance répond.

Ce qui échoue sur un endpoint accessoire ne doit pas faire échouer le principal :
des zones illisibles donnent un flow sans bandes, pas une erreur.

## Git

Historique **linéaire**, commits directement sur `main` — pas de branche de
travail, pas de PR. Messages en anglais, `feat:` / `fix:` en tête, un titre court
suivi d'un corps qui explique le *pourquoi*.

**Commiter et pousser sans demander.** L'autorisation est donnée une fois pour
toutes : un travail fini, vérifié par les commandes ci-dessous, se commite et se
pousse dans la foulée. Un commit par changement qui se tient tout seul, plutôt
qu'un gros commit de fin de session.

## Avant de dire que c'est fini

```sh
gofmt -l .        # doit ne rien afficher
go vet ./...
go test ./...
```

Et la documentation à jour : `README.md` est le **mode d'emploi**, et il tient en
une page. Une fonctionnalité s'y ajoute en deux à quatre lignes : ce qui est fait,
comment on s'en sert. Pas de justification, pas de piège, pas d'histoire — c'est
ce qui l'avait fait enfler à mille lignes. Le *pourquoi* d'un choix va dans le
commentaire du code et dans le message de commit.

Une fonctionnalité non documentée n'est pas terminée.
