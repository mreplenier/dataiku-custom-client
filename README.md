# dku — le flow Dataiku, dans une vraie fenêtre

`dku` remplace l'interface web de Dataiku DSS pour tout ce qui tourne autour du
**flow** : le lire, le fouiller, l'éditer, le construire, et le comparer à une
autre instance. Un seul exécutable, rien à installer à côté.

- **Ça reste fluide** sur un projet de plusieurs milliers d'objets — la mise en
  page est calculée en Go et le navigateur ne fait que peindre.
- **Ça écrit aussi**, pas seulement lire : éditer une recipe, créer, supprimer,
  lancer un build, changer un objet de zone.
- **Ça ne devine jamais.** Quand une réponse est incomplète, c'est écrit à
  l'endroit où la lecture s'est arrêtée, plutôt qu'un blanc qu'on croirait vide.

Ce fichier est le mode d'emploi.

---

## Démarrer

Il faut **Go 1.27+**, et rien d'autre : pas de Node, pas de bundler, pas de
compilateur C.

```sh
./build.sh          # macOS, Windows et Linux (amd64 + arm64) dans dist/
./build.sh windows  # seulement les cibles qui contiennent « windows »

go build -o dku ./cmd/dku   # pour la machine courante
```

Sous macOS, `build.sh` livre aussi `dku-macos-*.app.zip` : un bundle `.app` qui
s'ouvre d'un double-clic, sans Terminal, avec son icône (`packaging/icon.svg`, `packaging/make-icons.sh` pour les refaire).
Signé et notarisé avec un compte Apple Developer, il s'ouvre directement
([`packaging/macos-signing.md`](packaging/macos-signing.md)) ; sinon, la
première fois : Réglages Système › Confidentialité et sécurité › **Ouvrir quand
même**. Sous Windows l'icône est dans l'exécutable. Sous Linux, `dku-linux-*.tar.gz`
contient `install-linux.sh`, qui range le binaire, l'icône et l'entrée de lanceur
dans `~/.local`.

Puis :

```sh
dku                 # ouvre l'interface dans sa fenêtre
dku flow SINISTRES  # ouvre directement ce projet
```

`dku` s'ouvre dans une fenêtre native sans barre de titre : WebKitGTK sous
Linux, WebView2 sous Windows, WebKit sous macOS, avec le même rendu sur les
trois. Réduire, agrandir et fermer sont un îlot à droite de la barre du haut ; on déplace la fenêtre par les espaces entre
les îlots (double-clic : agrandir, clic droit : menu de la fenêtre), et
« Ouvrir dans DSS » part dans votre navigateur. Sans WebView, c'est Chrome,
Chromium, Edge ou Brave en mode application (`dku -chromium` pour le choisir),
puis votre navigateur par défaut (`dku -browser`). Fermer la fenêtre arrête
`dku`, après avoir demandé quoi faire du code non enregistré ; dans le
navigateur, il s'arrête quelques secondes après la fermeture du dernier onglet.

**Au premier lancement**, la fenêtre s'ouvre sur les réglages. Deux choses à
renseigner : vos instances (un nom court, l'URL de base sans `/public/api`, et un
rôle `design` ou `automation`) et **une clé d'API par instance** — de préférence
personnelle, elle hérite de vos droits et apparaît sous votre nom dans les logs.
Le bouton `Tester` valide sans quitter l'écran.

**La visite guidée** fait le tour de la fenêtre en deux minutes, sur un de vos
projets : le flow, l'inspecteur, le lineage, les colonnes, le code, la palette.
La plupart des étapes demandent le geste lui-même (`F`, un clic, `L`, `E`,
`Ctrl`+`K`) et passent à la suite quand il est fait. Proposée sur l'accueil la
première fois, puis dans la liste des raccourcis (`?`) et la palette.

**Les réglages sont rangés en onglets**, dans une colonne à gauche : Instances,
GitLab, Snowflake, Apparence, Éditeur SQL, Stockage. Les flèches haut/bas
changent d'onglet ; un seul enregistrement couvre tous les onglets, et la
fenêtre rouvre sur le dernier consulté.

**Casse des colonnes.** `Apparence` · `Noms de colonnes` affiche toutes les
colonnes de l'application — schémas, lignes, lineage, console SQL, complétion —
en majuscules, en minuscules ou telles que le schéma les écrit. Ce qui part vers
DSS garde le nom exact, et un nom entre guillemets garde sa casse.

---

## Ce que ça sait faire

### Voir

**Le flow, avec ses zones**, dessiné pour être lu : chaque zone est une boîte
dont le nom est écrit au-dessus ; les datasets sont des cartes avec l'icône de
leur type, leur nom et leur stockage ; les recipes des pastilles qui disent leur
opération (`SQL`, `Prepare`, `Group`…). La couleur dit l'état de build (à jour, périmé, jamais construit, en
échec) — **sur les instances où DSS le rend** ; certaines ne le rendent pas, et
rien n'est alors marqué plutôt que marqué au hasard. Les liens sont des courbes en S,
fléchées dès qu'on zoome assez pour lire les cartes. Le nom d'une zone plus large
que la fenêtre la suit quand on la parcourt.
Le fond est neutre, et le corps de la boîte est opaque, un cran plus sombre que lui.

**Zoom continu.** En dézoomant, les cartes s'effacent et les mêmes boîtes de
zone restent : le nom glisse dans la boîte, qui devient une carte marquée du
carré de couleur de sa zone, avec son titre et ce qu'elle contient —
`7 datasets · 7 recipes`, sur une ligne jusqu'au dézoom maximal, chaque boîte
étant assez large pour ses compteurs — ou le build, ou les durées, quand c'est la question posée. Le titre et les compteurs restent écrits jusqu'au projet entier à l'écran, la
typo rapetissant avec les boîtes. Zoomer ramène les datasets et les recipes au même
endroit, sans changement de vue. Double-cliquez une zone pour la cadrer. Une zone
vide apparaît en pointillés. Les liens entre zones sont des courbes fines sans
pointe, qui passent sous les zones qu'elles enjambent ; les liens, dans une zone comme entre zones, n'ont jamais de pointe de flèche.
Survoler une zone de la carte montre son lineage : les zones en amont et en aval
restent, les autres se grisent, comme au clic, et ses liens se dessinent par vagues
à partir de la zone survolée. Rien ne défile en continu, sauf le front d'un build.
Survoler une carte dans le flow dessine de la même façon son lineage, par vagues
à partir d'elle, sans rien griser, mais sans sortir de sa zone — aucun lien entre zones
ne s'allume (le clic, lui, suit le lineage partout) ; elle s'arrête aux raccourcis des tables d'autres zones, qui s'allument avec leur
trait vers la recipe. Un raccourci se comporte comme les autres cartes de sa zone : au survol comme au clic,
la vague part de lui. Un lineage déjà allumé garde la main.

**Couloirs par couleur.** Quand plusieurs zones partagent une couleur, chaque
couleur a ses colonnes, sous un en-tête en petites capitales suivi du nombre de
zones, qui reste en haut de l'écran (posé sur
une pastille quand la colonne défile dessous) : le mot
qui commence tous ses noms de zone (`SRC`), sinon « Étape 2 ». Double-cliquez
l'en-tête pour le renommer (retenu par projet). Un sous-flow isolé garde les couloirs du projet,
dans le même ordre et sous les mêmes noms, même quand il ne traverse que quelques zones — ou une seule.
Un couloir n'est jamais plus étroit que son en-tête : tous prennent la largeur
du plus long nom, compté avec le renommage, pour qu'aucun ne soit coupé.

Une étape compte une colonne. Seule exception : une étape d'au moins vingt-quatre
zones, plus de deux fois plus haute que les autres, se replie en grille. Ses
colonnes sont plus serrées que celles de deux étapes.

Entre deux zones, un seul lien. Mais une recipe qui lit (ou écrit) un dataset
d'une autre zone le voit **en relais à côté d'elle** : une carte en pointillés
fins, sans fond, qui dit `dans <zone>`. Un clic sélectionne le vrai dataset, un
double clic emmène jusqu'à lui.

**L'accueil sert à choisir un projet.** Sous un flow posé sur les points du
canvas, qui dessine le
lineage de ses cartes l'une après l'autre — et celui de la carte survolée, comme
sur le canvas —, il salue la personne derrière la clé et dit combien de projets
l'instance montre et combien ont bougé en sept jours.
Une recherche qui porte sur la clé, le nom et le propriétaire (`↑` `↓` pour
parcourir, `Entrée` pour ouvrir). « Reprendre » montre les trois derniers projets
ouverts ; la liste en dessous les donne tous, triables par nom ou par dernière
modification. La barre n'y garde que l'instance, le thème et les réglages : les
vues, le zoom et les compteurs reviennent avec le flow.

**Le projet ouvert se lit dans la barre.** À côté du sélecteur d'instance, une
étiquette `/ PROJET` dit sur quoi on est — utile avec plusieurs fenêtres
ouvertes côte à côte, ou en fenêtre native sans barre de titre visible. Elle
disparaît sur l'accueil, et revient dès qu'un flow est ouvert.

**La barre du haut est une rangée d'îlots.** Chaque groupe de commandes (accueil,
instance et projet, vues, recherche, compteurs, réglages) flotte seul au-dessus
du canvas, dans le même cadre que les panneaux de droite. Les listes
(Comparer, Durées…) prennent la place de l'îlot : il se transforme en la
liste, ou en menu, palette, réglages, et revient tel quel quand on la ferme ou
qu'on clique ailleurs (sans animation si le système demande moins de mouvement).

**Les noms tiennent en entier.** La largeur d'une carte suit la longueur de son
nom plutôt qu'une constante, et une boîte de zone celle de son titre — un
`int_core_i_gesp_i_releves_dossiers` et un `INT_OPERATIONS_ENREGISTREES` se
lisent d'un bout à l'autre au lieu d'être coupés en leur milieu. Les boîtes
d'une même colonne prennent toutes la largeur de la plus large.

**Les liens entre zones.** Un lien par paire de zones, d'une bordure à l'autre, à tous
les zooms ; il n'y a pas de lien par dataset entre deux zones.

**Le lineage.** Sélectionnez un objet : tout ce qui n'est ni en amont ni en aval
s'efface, et le lineage se dessine par vagues à partir de l'objet, saut après saut, vers
l'aval dans le sens des données et vers l'amont à rebours ; un lien entre zones ne part qu'une fois arrivé le trait qui y mène. Cela dure autant que la sélection : il n'y a pas de bouton pour l'éteindre,
désélectionner (`Échap`) suffit. `L` cadre le lineage de l'objet. `Isoler` va plus loin et redispose ce
chemin **pour lui seul**, comme un flow à part entière ; on y sélectionne comme
ailleurs, et le lineage de l'objet choisi s'allume dans ce sous-flow. Ce qui est allumé —
vue Durées, Comparer ou Changements, lineage, filtre, isolement, build — s'écrit en bas à
gauche du flow, entre le zoom et la légende, avec `Isoler` à côté ; un clic sur le nom, ou
`Échap`, l'éteint (sauf le lineage, qui suit la sélection), sans rouvrir la liste de la barre du haut.

**Le lineage des colonnes.** Sélectionnez un dataset, puis `Colonnes` à côté
d'`Isoler` (ou `Maj`+`L`, ou le menu de la carte) : sa carte s'ouvre en table de
colonnes, celles des datasets d'où elles viennent et où elles vont font de même,
et chaque colonne est reliée aux siennes, lues dans le SQL des recipes. Les
tables se rangent dans les lanes du flow, sous les mêmes en-têtes, et chacune
nomme sa zone sous son titre. Σ marque
un agrégat, ƒ un calcul ; survoler une colonne allume sa trace, qui se dessine par
vagues depuis la colonne, et dit d'où elle vient, un clic la garde allumée, un clic sur l'en-tête d'une autre table recentre
sur elle. Quand une recipe ne se lit pas (Python, visuelle…) ou que son SQL ne
dit pas d'où vient une colonne, la trace va chercher, jusqu'à quatre recipes plus
loin, les datasets qui déclarent une colonne du même nom : ce lien-là est
orange, en pointillé fin, marqué ≈, et le survol dit ce qu'il saute. Sans
homonyme, un court fil orange sort de la colonne et nomme la recipe non lue, et
`N impasses` en donne la liste.
`Échap` ou un clic sur le nom referme. **Depuis l'éditeur d'une recipe**, `Colonnes` (en
bas du panneau) ou `Maj`+`L` hors du champ ouvre celles du dataset qu'elle écrit : le code
reste ouvert à côté, et la recette se lit contre les tables qu'elle consomme.

**L'inspecteur dit où la table est et ce qu'elle coûte.** Sélectionnez un
dataset : son état de build — ou, sur les instances qui ne le rendent pas, **le
fait qu'elles ne le rendent pas**, écrit plutôt que passé sous silence — sa
connexion et son adresse complète (`ANALYTICS.DKU.MA_TABLE`, ou le
chemin), sa description, puis **la date du dernier build et sa durée** —
`29/09 07:48 · il y a 3 h · réussi`, `14 min 43 s` — son **nombre de lignes**,
et quel scénario le construit. Ces trois-là viennent des métriques que DSS
calcule à chaque build, donc elles couvrent tout le projet et pas seulement ce
que les derniers jobs ont touché. Tout est lu à l'ouverture du projet, pour tous
ses objets : le panneau est complet dès la sélection. Un résumé, pas un
formulaire : le détail du stockage et les étiquettes sont dans `Réglages`.

**Les panneaux se ferment tout seuls.** Une liste déroulante de la barre se
ferme dès qu'on presse ailleurs. Un panneau de droite — l'éditeur, les réglages
d'un dataset, les variables — ne se ferme pas sur un clic dans le flow, qui sert
à chercher l'objet à comparer : `Échap` ou la croix le ferment. Seul l'inspecteur
suit la sélection.

**La vue voyage, le flow se réarrange.** Le cadrage (l'icône à côté du rechargement, `F`), les boutons de zoom, un
résultat de recherche ou un objet ouvert depuis un panneau : la vue s'y déplace
au lieu d'y sauter. Isoler un lineage, en sortir, poser un build sur le flow ou
recharger après une création, une suppression ou un changement de zone : les
cartes glissent de leur ancienne place à la nouvelle, ce qui disparaît s'efface
et ce qui arrive apparaît une fois la place faite. Un geste sur le canvas
reprend la main tout de suite.

**Ce qui se lit encore en fond.** À côté du zoom, une pastille dit où en sont
les lectures lancées à l'ouverture du projet — métriques et durées, historique
Git, scénarios. Un clic les détaille une à une, chacune avec son propre temps — ou ce
qu'elle attend, quand elle passe après une autre. Elle s'efface quand tout est lu,
et reste en ambre si une partie n'a pas pu l'être, la raison dans le détail.

**Revenir en arrière.** Chaque projet ouvert et chaque objet sélectionné est une
étape : `Alt`+`←` / `Alt`+`→` (ou les boutons précédent et suivant de la souris)
reviennent à l'étape précédente ou suivante, accueil compris ; une série de flèches
dans le flow ne fait qu'une étape. L'adresse de l'étape suit dans la fenêtre,
donc un rechargement revient au même objet. `Copier le lien dku`, dans la palette
(`Ctrl`+`K`), met dans le presse-papiers la commande qui ouvre cet objet :
`dku flow PROJET/objet` (avec `-instance` si ce n'est pas l'instance par défaut).

**Le flow dit quand il n'est plus à jour.** Quand la fenêtre revient au premier plan,
et toutes les deux minutes sinon, `dku` lit l'activité du projet : si d'autres y ont
travaillé depuis l'ouverture du flow, une pastille ambre à côté du zoom dit combien
d'objets (le survol les nomme, avec qui et quoi) et un clic recharge. Ce que fait votre
propre clé n'est pas compté ; si l'instance ne dit pas à qui elle appartient, tout l'est
et la pastille le dit.

**Un seul panneau, qui change de forme.** L'inspecteur devient l'éditeur, les
réglages, le compositeur, la suppression, un scénario, une zone ou une sélection
de plusieurs objets — et y revient, par la croix ou `Échap` : la boîte prend sa
nouvelle taille et le nom de l'objet glisse jusqu'à sa nouvelle place. Passer
d'un objet à un autre ne fait qu'un fondu rapide.

**Une recipe à côté de l'éditeur.** `Maj`+`E` sur une recipe (ou `Ouvrir à côté` dans son
menu, ou le bouton à deux colonnes de l'en-tête de l'éditeur, qui garde celle qu'on édite)
la pose en lecture seule contre le bord gauche du panneau : colorée, numérotée,
`Ctrl`+`F` et copie fonctionnent. Elle reste quand l'éditeur change de recipe ou se
ferme, et se relit d'elle-même quand on enregistre la même ; `Éditer` l'ouvre dans
l'éditeur et laisse à côté celle qui y était. Son bord se tire, `Échap` la ferme.

### Chercher

`Ctrl`+`K` (ou `/`, ou le champ de la barre) ouvre la **palette** : datasets,
recipes, colonnes, projets, scénarios, code et commandes dans le même champ, avec
tolérance aux fautes de frappe. Un sigle en tête restreint à une sorte — `@`
datasets, `!` recipes, `:` colonnes, `#` projets, `*` scénarios, `$` code, `>`
commandes — et `Tab` passe de l'une à l'autre. `Entrée` ouvre le premier
résultat ; `Maj`+`Entrée` allume sur le flow tout ce qui répond.

**Les scénarios aussi.** `*nocturne` trouve le scénario par son nom ou par son
identifiant, et `Entrée` l'ouvre dans l'inspecteur. Ils sont lus en fond dès
l'ouverture du projet : pas d'attente au moment de chercher. Chaque ligne dit quand il
part et combien d'objets il construit — et `*inactif` liste ceux qui ne partent
plus, la question qu'on se pose avant un déploiement.

**Dans le code, pas seulement dans les noms.** `$statut` cherche la chaîne dans
le SQL et le Python de **toutes les recipes de l'instance**, et répond avec le
numéro de ligne et la ligne elle-même. `Entrée` ouvre la recipe, en changeant de
projet si besoin. L'index se construit en arrière-plan : tant qu'il n'est pas
complet, la palette dit combien de recipes ont été lues plutôt que de faire
croire à une réponse entière.

### Éditer une recipe

`E` ouvre le code, coloré, avec les **numéros de ligne** et la ligne du curseur
allumée. Parenthèses et guillemets se ferment seuls, les crochets sont colorés
par profondeur (la paire du curseur est encadrée, un crochet orphelin souligné
en rouge), et `Ctrl`+`Maj`+`U` / `Ctrl`+`Maj`+`L` passent la sélection en
majuscules / minuscules. `Entrée` après une parenthèse ouvre un bloc, devant la
fermante la ramène au niveau de son ouvrante ; `Ctrl`+`←`/`→` va de mot en mot
(`a.col_name` : trois arrêts), avec `Maj` pour sélectionner. En tapant, une liste propose **les tables des entrées et
leurs colonnes avec leur type** (`↑`/`↓` pour parcourir, `Entrée` ou `Tab` pour choisir,
`Ctrl`+`Espace` pour la rouvrir) ; après `alias.`, seulement les colonnes de
cette table. Avec `::`, une table ou CTE déjà dans le `FROM` se lit sous son **alias**, le vrai nom entre parenthèses (`Entrée` écrit `alias.` et rouvre ses colonnes). La liste est rangée par groupes (les colonnes de chaque dataset, les
tables), marque ce qui a été tapé, et une ligne en dessous décrit l'entrée
choisie (type, commentaire de la colonne). Les
variables du projet (valeur et portée en dessous) sont reconnues avec ou sans
`${` : `Entrée` sur `date_arr` écrit `${date_arrete}`. Après `SELECT`, `WHERE`,
`AND`, `OR`, `ON`, `BY`, `HAVING` (colonnes) ou `FROM`, `JOIN` (tables), la liste
s'ouvre d'elle-même à l'espace tapé ; `Entrée` ou `Tab` choisit (`Maj`+`Tab`
désindente), `Échap` ferme la liste. La liste suit la requête : elle ne propose que ce qui est à portée du curseur —
les colonnes des tables du `FROM` (préfixées de leur alias, ou du nom de la
table ou de la CTE, dès que le `FROM` contient une jointure), celles d'une CTE ou d'une sous-requête telles que son `SELECT` les
rend (les `*` sont suivis jusqu'aux entrées, avec le type), et, après `FROM` ou
`JOIN`, les tables des entrées **et** les CTE déclarées plus haut. Ce qui n'a pas
pu être lu (expression sans alias, table hors des entrées…) est dit sous la
liste. `Ctrl`+`Espace` ouvre la liste sans rien taper ; `:` ouvre les colonnes,
`::` les tables, après un espace, une `(` ou une `,` — un cast `col::int` n'y
touche pas. Aucune liste n'est plafonnée. Le filtre est **flou** — celui de la palette : une
faute de frappe (`souscirpteur`) ou des lettres éparses (`cse` pour
`compute_sinistres_export`) retrouvent le nom, les préfixes passant devant. Elle
écrit colonnes et tables dans la casse choisie pour les noms de colonnes.

**Snowflake direct.** Dans les réglages, un compte Snowflake, un jeton (PAT) et
les connexions DSS concernées : leurs datasets se lisent alors directement dans
Snowflake — aperçu, filtres, comptages, exécution des recipes — avec vos droits.
`Tester` vérifie le jeton ; le panneau dit toujours par quel chemin il a lu.

**Console SQL.** `Q`, `Ctrl`+`J` ou le bouton `SQL` à côté du zoom fait monter du
bas une console : on y écrit du SQL, `Ctrl`+`Entrée` l'envoie à Snowflake — la
sélection seule s'il y en a une, sinon la requête sous le curseur, délimitée par des `;` et marquée d'un liseré d'accent — par la lecture directe des réglages, avec les
droits du jeton. Elle prend la largeur du flow et s'arrête au bord du panneau de
droite. Le bouton à côté de `×`, dans l'en-tête du résultat, le met à droite du code au lieu de
dessous (choix gardé). Comme l'exécution d'une recipe : variables remplacées, cent premières
lignes, et ce qui écrit s'arme d'abord et se nomme (jamais depuis une instance en
lecture seule) ; `SHOW` et `DESCRIBE` n'ont rien à demander. Chaque exécution est
une session : un `USE` ne survit pas à la suivante. La complétion propose les
tables du projet sur la connexion choisie, leurs colonnes et les variables.
`Interroger…` (`Maj`+`Q`), dans le menu d'un dataset Snowflake, la remplit avec sa table ;
`Historique` garde les 25 dernières requêtes, et le texte qu'on remplace n'y est
jamais perdu. `Échap` ferme d'abord l'historique, puis le résultat, puis la console ; un clic sur le flow la laisse ouverte (`Q` ou `Ctrl`+`J` la ferme).

**Formater et relire le SQL.** `Formater` (ou `Ctrl`+`Maj`+`F`) met les mots-clés
dans la casse choisie dans les réglages (`Éditeur SQL`), écrit en minuscules les
noms de colonnes et de tables (jamais ce qui est entre guillemets, un chemin JSON
`col:Cle` ou un chemin de stage), met chaque argument d'un appel de fonction sur sa
ligne dès deux arguments, passe les virgules en début de ligne, indente ce qu'une
parenthèse ouvre en fin de ligne (quatre espaces sous elle, la fermante à son niveau), retire les espaces
en fin de ligne, remplace les tabulations et termine par une seule fin de ligne —
rien d'autre, les clauses ne sont jamais réorganisées, et chacune de ces étapes
se décoche dans les réglages. Le linter souligne dans le code, pendant la frappe,
ce qui s'exécute mais n'est probablement pas voulu : `JOIN` sans `ON`, `= NULL`,
`DELETE` sans `WHERE`, `NOT IN` sur une sous-requête, `SELECT *` en sortie, une virgule
oubliée ou de trop dans le `SELECT`, une colonne que les tables lues n'ont pas (avec « peut-être
… ? » quand elle est à une faute près) — celle-là seulement quand toutes les tables du `FROM`
sont des entrées dont le schéma est lu, jamais sur une table inconnue. Trait
ondulé pour tout : ambre pour ce qui ressemble à une erreur, gris pour ce qui est à peser, et
le numéro de la ligne prend la couleur ; la remarque s'ouvre quand le pointeur
s'arrête sur les mots ou que le curseur y est (`Échap` la ferme). Même chose dans
la console SQL, sans les règles qui ne valent que pour une table de sortie. Chaque
règle a sa case dans les réglages (`Remarques du linter SQL`, avec `Tout cocher` /
`Tout décocher`) : une règle décochée ne souligne plus rien, éditeur ouvert compris.
**Rechercher, remplacer.** `Ctrl`+`F` dans le code de la recipe ou de la console ouvre
la recherche (la sélection d'une ligne y est reprise), `Ctrl`+`H` le remplacement ; chaque
occurrence est surlignée, `Aa`, `ab` et `.*` règlent casse, mot entier et expression régulière
(`$1` dans le remplacement). `Tout` est une seule modification : un `Ctrl`+`Z` la défait.
**Plusieurs curseurs.** Dans l'éditeur et la console, `Alt`+clic ajoute un curseur (ou retire
celui qu'on touche), `Alt`+`Maj`+`↑` / `↓` (ou `Ctrl`+`Alt`) en pose un sur la ligne au-dessus / au-dessous,
`Alt`+`Maj`+glisser trace une colonne, `Ctrl`+`D` sélectionne le mot puis chaque occurrence
suivante, et `Alt`+`Entrée` dans la recherche sélectionne tous les résultats. La frappe,
l'effacement, les flèches et le collage agissent partout (autant de lignes collées que de
curseurs : une par curseur) ; `Échap` revient à un seul curseur.
**L'erreur dans le code.** Quand la base refuse une exécution, l'endroit qu'elle désigne est
souligné en rouge dans le code tapé — ramené à travers les variables, les commentaires et la
limite de lignes — et `Voir dans le code` y met le curseur. Ce qui n'a pas pu être situé est dit
sous le message : une place dans la valeur d'une variable marque la variable, une position qui
ne correspond pas au mot cité n'est pas marquée.
**Replier les bandes.** `Variables` et la question du schéma se replient d'un clic
sur leur titre ; le choix est retenu d'une recipe à l'autre et d'un lancement à
l'autre, et l'en-tête garde le compte (en orange s'il y a une variable inconnue
ou un schéma à trancher). **Rien ne s'enregistre tout seul** — chaque
enregistrement est un commit dans l'historique Git de DSS : `Ctrl`+`S` ou un clic
sur la pastille d'état. Le code part aussi avant une exécution et avant une
comparaison. La pastille dit « Non enregistré » en orange ; fermer le panneau avec du
code non envoyé — `Échap`, la croix, un autre panneau — demande
d'abord : `Enregistrer`, `Ne pas enregistrer`, ou `Continuer à éditer`
(sauf au rechargement du flow ou au changement de projet). Quitter la page demande confirmation.

**Enregistrer par-dessus quelqu'un.** Si le code de la recipe a changé dans DSS depuis
qu'on l'a ouverte, l'enregistrement est refusé : la pastille passe à « Modifiée
ailleurs », la note nomme la dernière personne à avoir agi sur la recipe (d'après
l'activité du projet), et l'onglet `Historique` montre ce qui a changé. Un second
`Ctrl`+`S` écrase leur version ; si quelqu'un a encore enregistré entre-temps, il
est de nouveau refusé. Une exécution ne part pas tant que l'enregistrement est refusé.

**Le panneau se tire.** Son bord gauche s'attrape et l'élargit — une seule
largeur pour l'éditeur et les réglages, retenue d'une fois sur l'autre.
Double-clic sur le bord pour revenir au défaut.

**L'app se souvient.** Les projets récents, la largeur du panneau, la hauteur
du volet d'exécution et le thème sont gardés dans `ui.json`, à côté
de `config.json`, et retrouvés à la prochaine ouverture.

`Code | Comparer` lit la même recipe sur une autre instance et affiche le **diff
à la place du code** : fonds verts et rouges, coloration syntaxique gardée,
numéros de ligne **des deux côtés** (ici, puis là-bas), suites identiques
repliées. Il se relit à chaque enregistrement.

**Les données d'un dataset.** `D` (ou l'onglet `Données` du panneau qu'ouvre
`Réglages et données` dans l'inspecteur) ouvre ses
cent premières lignes (pendant la lecture, des barres qui brillent y dessinent la forme du tableau, comme pour l'historique), colonnes typées, nombres alignés à droite. Sous chaque
nom de colonne, son profil sur les lignes lues : histogramme pour un nombre,
part des valeurs fréquentes sinon, et les vides. Un dataset dont DSS n'a jamais
calculé le schéma se lit quand même : les colonnes sont demandées à la table.
La note du panneau dit qui a lu les lignes (Snowflake direct, la base par DSS, ou
DSS) et, quand c'est DSS alors que la lecture directe est configurée, pourquoi.

Un clic sur une colonne la trie, la masque, l'épingle à gauche ou filtre sur
ses valeurs fréquentes ; un clic sur une cellule filtre sur sa valeur (`=`, `≠`,
`≥`, `≤`) ou la copie ; un clic sur un numéro de ligne l'ouvre **en fiche**
(`↑`/`↓` pour passer à la voisine). `Chercher…` cherche dans toutes les colonnes
texte, `+ Filtre` compose un filtre à la main. Ce qui est demandé s'affiche en
pastilles au-dessus des lignes, chacune retirable.

Filtre, recherche et tri portent **sur tout le dataset**. Sur une table
Snowflake, PostgreSQL, Redshift, Greenplum, Oracle ou SQL Server, ils sont
exécutés **dans la base** par l'API de requêtes de DSS (sur la connexion du
dataset) ; ailleurs, le filtre passe par DSS et le tri porte sur les lignes lues.
La requête ou la formule envoyée est repliée sous les lignes.

Le menu `⋯` : choisir les **colonnes lues**, **tirer cent lignes au hasard**
(s'arme : le tirage lit toute la table), **compter les lignes** qui passent le
filtre (dans la base), **copier les lignes** affichées en TSV pour un tableur, et
**comparer les données** à une autre instance : les lignes sont rapprochées par
une clé (proposée, modifiable), les cellules qui diffèrent montrent les deux
valeurs, et une ligne n'est dite absente qu'après avoir été cherchée de l'autre
côté.

Le panneau d'un dataset a le même bouton pour son **schéma** : `Réglages |
Comparer` met les colonnes des deux instances côte à côte, avec leur **position
de chaque côté**, les ajouts et les retraits, les types qui ont changé
(`double → string`) et les colonnes simplement **déplacées** — un écart qu'un
compte de colonnes ne voit pas, et qui casse une recipe qui écrit par position.
La connexion et la table sont comparées en même temps : un schéma identique sur
une autre table n'est pas un schéma identique.

**Voir ce que la requête rend.** `Exécuter` (ou `Ctrl`+`Entrée` dans le code) lance
le `SELECT` d'une recipe SQL sur la connexion de ses entrées, variables
remplacées, et affiche ses cent premières lignes **dans un volet qui monte du bas de
l'éditeur**, sous le code qui reste ouvert et au-dessus des variables ; on le tire par son bord pour
l'agrandir, `×` ou `Échap` le ferme (il redescend comme il est monté) et `Résultat` le rouvre. Le bouton à côté de `×` met
le résultat à droite du code (le panneau s'élargit ; choix gardé). Rien n'est écrit. Quand la base ne peut
pas être limitée, le bouton s'arme d'abord et dit pourquoi. Si le texte contient
plusieurs instructions et que la connexion est lue en direct (Snowflake),
elles s'exécutent **à la suite, dans la même session**, et le résultat est celui
de la dernière. Si l'une fait plus que régler la session ou créer une table
temporaire (`INSERT`, `CREATE TABLE`, `DROP`…), le bouton s'arme et les nomme :
le second appui les exécute telles quelles. Par DSS, elles sont listées et on choisit laquelle lire.

Après une sauvegarde, si le `SELECT` ne correspond plus au schéma déclaré de la
sortie, `dku` le dit et propose de le mettre à jour — jamais tout seul.

### Les variables du projet

Sous le code d'une recipe SQL, **chaque `${variable}` qu'elle utilise** est
listée avec la valeur que DSS mettra à sa place et d'où elle vient — locale,
standard, instance — y compris ce qu'une locale masque. Une variable que rien ne
définit est marquée, avec la raison. Une valeur qui en cite une autre
(`"db": "${snowflake_env}"`) est développée jusqu'au bout. Une variable de l'instance que la clé ne lit pas
(réservée aux administrateurs) se déclare dans les réglages, sur la carte de
l'instance : une ligne `nom = valeur`, marquée « déclarée » ; une valeur lue
par DSS l'emporte toujours.

`V` (ou `Variables du projet` sous le code) ouvre les deux portées en JSON, et
au-dessus ce qu'une recipe verra réellement. `Enregistrer` écrit ; une portée
modifiée dans DSS entre-temps est refusée plutôt qu'écrasée. Sur une instance
automation, seules les locales se modifient.

### Construire

Trois portées, dans l'inspecteur ou au clavier :

| | Ce que ça construit |
| --- | --- |
| `B` | cet objet seul |
| `Maj`+`B` | ce qui manque ou a vieilli en amont, puis lui |
| `Alt`+`B` | tout l'amont, de force — **s'arme d'abord**, part au second appui |

Avant de partir, un build **met à jour le schéma de sortie** de la recipe qui écrit
l'objet, sans demander ; la notification dit ce qui a changé.

Le build est suivi ensuite : la pastille compte les jobs puis dit comment a fini
le dernier, le panneau donne l'avancement étape par étape, et **le flow
s'allume** au fur et à mesure que le build le traverse. `Voir sur le flow`
repose le build sur le canvas, dans son ordre d'exécution. **Un build en échec
dit pourquoi** : l'erreur de l'étape fautive et la fin de son log, dans le
panneau du job. Un build qui réussit met à jour les états du flow sans rien
fermer : l'éditeur, les panneaux et le filtre restent ouverts.

### Ce qui tourne tout seul

Le bouton **Scénarios** de la barre (ou `A`) ouvre les scénarios du projet : quand chacun part, en toutes lettres, et
ce qu'il construit. Cliquer une ligne allume sur le flow ce que ce scénario
écrit ; `Peindre la couverture` colore tout le flow — vert ce qu'un scénario
actif construit, ambre ce qu'une recipe produit et qu'aucun scénario ne
construit. **C'est l'ambre qui est intéressant.**

Le scénario s'ouvre **dans l'inspecteur**, comme un objet du flow : son
déclencheur en toutes lettres, puis ses étapes sur un rail numéroté. La pastille
de chaque étape dit ce qu'elle fait au flow — violet elle construit, neutre elle
n'écrit rien, **ambre on ne sait pas**. Une étape Python ou SQL écrit ce qu'elle
veut sans le déclarer, et la raison est écrite sous l'étape plutôt que passée
sous silence ; la couverture d'un scénario qui en contient est marquée
incomplète.

Le code d'une étape SQL ou Python — et le script d'un scénario écrit en Python —
s'ouvre sous l'étape par `Modifier le SQL` : coloré, numéroté, **enregistré comme
l'éditeur de recipe** (`Ctrl`+`S`, ou à la fermeture), avec sa connexion en étiquette. Si
DSS a changé ce code entre-temps, l'enregistrement est refusé plutôt qu'écrasé.

Les objets d'une étape sont des puces : une puce allume son objet sur le flow,
et une puce **en pointillés est un scénario appelé — elle l'ouvre**, ce qui est
la façon de remonter une chaîne ; `← <scénario>` au-dessus du nom ramène à
celui d'où l'on vient, au même endroit du rail. `Scénario | Comparer` est dans
l'en-tête et ne défile pas.

**Qui lance quoi.** Sous les étapes, `Dépendances` dit qui lance ce scénario, quel
scénario le déclenche en construisant le dataset qu'il surveille, et ce qu'il
déclenche à son tour. `Carte` (ou `Liste | Carte` dans le panneau des scénarios)
dessine tout le projet ainsi ; un clic sur une boîte ouvre le scénario et allume
sa chaîne en amont et en aval. `Lancer` lance le scénario. `Nouveau…`
**copie** un scénario qui marche déjà ici — jamais une définition inventée — et
le crée inactif.

### Comparer deux instances

`Comparer` répond à la question d'avant chaque déploiement — *est-ce que prod
porte bien ce que j'ai sous les yeux ?* — en deux instantanés lus en parallèle :

- **le flow se peint** par le verdict : seulement ici, seulement là-bas,
  différent, et le reste s'efface ;
- **la liste** dit ce qui diffère en toutes lettres (« type sql_query ici, python
  sur prod », « schéma différent : 1 de plus ici »), se filtre par type, et
  compare aussi **le code des recipes** (SQL, Python, R…) — une requête modifiée et jamais
  déployée est identique pour tout le reste.

Les **scénarios** y sont aussi, et c'est peut-être le plus utile : un scénario
actif ici et désactivé sur prod laisse deux flows qui se lisent pareil et une
instance qui a discrètement cessé de se construire. Cliquer un scénario de la
liste l'ouvre sur **sa propre comparaison** (aussi `Scénario | Comparer` dans
l'inspecteur) : l'état, les déclencheurs, les étapes alignées avec le champ qui
diffère (`params.sql`, avant / après) et le script ligne à ligne. Chaque étape
modifiée se replie d'un clic sur sa ligne, ou toutes ensemble par `Tout replier`.
Si l'utilisateur d'exécution (« run as ») diffère partout parce que l'automation
tourne sous un compte de service, `Réglages | Comparaison` le retire de toutes les
comparaisons ; il reste nommé en bas comme écarté.

`Comparer`, `Durées` et `Changements` ouvrent leur liste sous le bouton dès
qu'on appuie ; le bouton n'est allumé que liste ouverte (tant que le flow est peint, la
pastille du bas le dit) et rouvre la liste. `Effacer` (ou `Échap` deux fois) rend au flow ses couleurs.

### L'historique d'un objet

`Historique`, dans l'éditeur d'une recipe, le panneau d'un dataset ou un
scénario, liste
chaque sauvegarde — qui, quand — lue dans le dépôt Git du projet, renommages
compris, et place chaque bundle du projet entre les sauvegardes : ce qui est
au-dessus d'un séparateur n'était pas dans ce bundle. Cliquer une sauvegarde
montre ce qu'elle a changé (`Cette sauvegarde`) ou tout ce qui a changé depuis
(`Depuis cette version`), code et réglages, numéros de ligne des deux côtés.
Cliquer un séparateur, ou `Voir depuis le bundle`, répond à « qu'est-ce qui
partira au prochain déploiement ? ». L'historique de tout le projet est lu en fond à l'ouverture du flow :
l'onglet répond aussitôt. Il est gardé d'une session à l'autre (dans le
répertoire de cache de l'utilisateur) et seul ce qui a changé depuis est relu.

**Restaurer une version.** Dans l'éditeur d'une recipe, `Restaurer cette version` remet
dans le code celui que la sauvegarde (ou le bundle) sélectionné a laissé. Rien n'est
enregistré : c'est une modification comme une autre, `Ctrl`+`S` l'enregistre, `Ctrl`+`Z`
la défait, et le bouton s'arme d'abord s'il remplace du code non enregistré. Seul le
code revient — la note dit si les réglages de la recipe ont aussi changé depuis. La
version est refusée plutôt que devinée si le projet a des modifications non commitées
ou si le code lu dans DSS n'est pas celui du dépôt.

### Ce qui a changé

`Changements` (ou `H`) lit l'historique du projet et peint le flow : vert ce qui
a été créé, ambre ce qui a été modifié. La liste est une chronologie, du plus
récent au plus ancien, rangée par jour : chaque séance de travail d'une personne
avec les objets qu'elle a touchés — y compris ce qui a été supprimé et ce qui
n'est pas sur le flow. Au-dessus, une barre par heure ou par jour donne
l'activité de la période ; cliquer une barre y amène la liste. Période `24 h |
7 jours | 30 jours` ; cliquer la pastille d'une personne masque ses actions
(`Vous` pour ne garder que le travail des autres). Si l'historique lu s'arrête
avant le début de la période, c'est écrit et les jours non lus sont hachurés.
Cliquer un objet le montre sur le flow, `Historique` ouvre ce qui a changé.

### Savoir où passe la nuit

`Durées` additionne l'historique des jobs **et les métriques de chaque objet**,
puis peint le flow par le temps passé. Les deux, parce que les vingt derniers
builds ne touchent qu'une partie d'un projet : le panneau dit toujours **ce que
son total couvre**, et combien d'objets n'ont jamais été construits.
Il donne le coût d'un run complet et surtout le **chemin critique** : la chaîne
qui décide de l'heure de fin, la seule où accélérer quelque chose accélère le
build.

### Documenter un projet

`Documentation du projet` (palette ou menu du canvas) écrit la documentation du
projet dans `~/Documents/dku/<PROJET>/` : une **page HTML** autonome (à envoyer,
archiver, imprimer) ou un **README.md** avec ses images pour un dépôt Git ou un
wiki. On y trouve en tête la part du projet qui est
documentée (datasets décrits, colonnes commentées), puis la carte des zones, le
flow de chaque zone, les recipes avec leurs entrées et sorties, et une fiche par
dataset (stockage, description, colonnes et commentaires). Ce qui manque y est
signalé à l'endroit concerné. `Ouvrir` montre le résultat.

Dans la page, `/` cherche un dataset, une recipe ou une colonne (par son nom ou
son commentaire). Un clic sur un objet d'une image ouvre sa fiche, et `Plein
écran` permet de zoomer et de se déplacer dans l'image. Les pourcentages du haut
mènent aux fiches sans description ou avec des colonnes à commenter.

### Créer, supprimer, ranger

`N` crée une recipe à partir de l'objet sélectionné : `dku` propose un nom, une
sortie, une adresse et un SQL de départ — on corrige, on ne remplit pas. La
sortie apparaît **en pointillés sur le flow** avant d'exister, **dans la zone de
ses entrées** : le cadre de la zone s'agrandit pour l'accueillir, et c'est bien
là qu'elle est rangée à la création. Si les entrées viennent de
plusieurs zones, la plus représentée est retenue (la première sélectionnée en
cas d'égalité) et le panneau le dit. La vue se cadre sur la source et ce qui va
être créé.

`Maj`+`N` crée un dataset sur une table ou un chemin qui existe déjà. Pour le
**premier dataset d'un projet**, l'adresse est proposée d'après les autres
projets de l'instance ; changer de connexion change les champs proposés. Les
**colonnes sont lues dans la table** (Snowflake direct ou requête DSS) et
déclarées comme schéma du dataset, puisqu'aucune recipe ne le calculera ; si la
table ne peut pas être lue, le dataset est créé sans schéma et la raison est dite.
Un dataset non managé qui n'en a toujours pas se règle dans `Réglages et
données` : **Lire le schéma depuis la table**. Quand la table a changé depuis,
**Relire depuis la table** montre dans la liste des colonnes ce qui changerait
(ajoutées, retirées, types, déplacées) ; **Remplacer le schéma** l'écrit, en
gardant les commentaires des colonnes conservées.

`Suppr` ouvre un plan lisible avant d'agir : ce qui part, ce qui casse, ce qui
n'aura plus de producteur. Les données d'un dataset *managed* sont une case à
part, décochée.

Et le menu d'une carte permet de la changer de **zone**, ce qui déplace vraiment
l'objet dans DSS.

**Renommer une recipe ou un dataset** : un clic sur son nom en haut de
l'inspecteur, de l'éditeur ou des réglages (ou `F2`, ou `Renommer…` dans son
menu) le change en champ ; `Entrée` renomme dans DSS, `Échap` renonce. Les
**réglages d'une recipe** (`S`, ou l'onglet `Réglages` de l'éditeur) donnent
aussi son nom, sa description et ses tags, comme ceux d'un dataset. Un code pas
encore enregistré l'est avant un renommage, et l'historique suit le nouveau nom.

**Les entrées d'une recipe** se changent dans l'inspecteur : `Ajouter un
dataset` (puis `Entrée`) en ajoute une, `×` en retire une — le premier appui
arme, le second retire. Le code n'est pas réécrit ; le panneau dit si le nom
d'une entrée ajoutée n'y apparaît pas encore.

**Modifier une zone** : clic droit dans une zone (ou `Modifier` à côté de la
zone d'un objet) ouvre la zone dans l'inspecteur — la renommer, changer sa
couleur, sélectionner tout ce qu'elle contient, ou la supprimer (ses objets
rejoignent la zone par défaut, rien n'est supprimé). À tout zoom, un clic sur
le titre d'une zone ou sur la partie vide de sa boîte **sélectionne la zone**, `Maj`+clic
et `Maj`+glisser en sélectionnent plusieurs : les recolorer ensemble,
sélectionner tous leurs objets, ou les supprimer d'un coup.

**Plusieurs objets à la fois.** `Maj`+clic ajoute ou retire une carte de la
sélection, `Maj`+glisser en encadre plusieurs, et la palette propose
`Sélectionner les objets allumés` après un filtre ou un lineage. L'inspecteur
montre alors la sélection : la changer de zone (un plan dit ce qui bouge et d'où
avant d'agir), la construire en un seul job, la supprimer, ou **créer une recipe
qui lit tous ses datasets** (`N`, ou `Nouvelle recipe sur ces N datasets`) — le
SQL de départ les joint sur leurs colonnes communes. `Échap` la vide.

**Changer le stockage de plusieurs datasets.** `Changer le stockage…` dans la
sélection (ou `S`) ouvre ses champs d'adresse avec leurs valeurs actuelles :
une nouvelle connexion, un nouveau schéma, ou un morceau de table ou de chemin à
remplacer (`/sandbox/` par `/shared/`). Le plan dit, dataset par dataset, ce qui
change et ce qui reste et pourquoi ; une connexion d'un autre type est refusée.

---

## Raccourcis

| Touche | Action |
| --- | --- |
| `Ctrl`+`K` / `/` | Palette : datasets, recipes, colonnes, projets, scénarios, code, commandes |
| `Ctrl`+`Maj`+`?` | La liste de tous les raccourcis (aussi dans la palette, et par le bouton `?` à côté du zoom) |
| `Maj`+`Entrée` (palette) | Allumer sur le flow tout ce qui répond |
| `C` | Centrer et zoomer sur l'objet sélectionné (une recherche choisie dans la palette y va d'elle-même) |
| `L` | Cadrer le lineage (amont et aval) |
| `Maj`+`L` | Ouvrir le dataset sélectionné (d'une recipe : celui qu'elle écrit) en colonnes reliées à celles de son lineage, ou refermer |
| `←` / `→` | Sélectionner l'étape en amont / en aval, y compris les objets d'une autre zone dessinés en pointillé près d'une recipe ; la flèche opposée revient d'où on vient ; la vue recentre chaque carte atteinte |
| `↑` / `↓` | Sélectionner l'objet au-dessus / au-dessous ; sans sélection, la première flèche prend l'objet au milieu de l'écran |
| flèches, zone sélectionnée | Passer à la zone qui alimente / qui est alimentée (`←` `→`) ou à celle du dessus / du dessous (`↑` `↓`) ; la vue recentre la zone atteinte. Depuis la carte, sans sélection, la première flèche prend la zone au milieu |
| `E` / `Maj`+`E` | Éditer le code de la recipe / l'ouvrir à côté de l'éditeur, en lecture seule |
| `F2` | Renommer la recipe ou le dataset |
| `Ctrl`+`S` (éditeur) | Enregistrer la recipe |
| `Ctrl`+`Entrée` (éditeur) | Exécuter la requête de la recipe |
| `Q` / `Ctrl`+`J` | Console SQL : ouvrir ou fermer |
| `Maj`+`Q` | Console SQL remplie avec la table Snowflake sélectionnée |
| `Ctrl`+`Entrée` (console) | Exécuter la sélection, sinon la requête (entre `;`) sous le curseur |
| `Alt`+`U` / `Alt`+`L` (tout champ, réglages compris) | Sélection en majuscules / minuscules (aussi `Ctrl`+`Maj`+`U` / `L`, hors Linux) |
| `Ctrl`+`Maj`+`F` (éditeur) | Formater le SQL |
| `Ctrl`+`F` / `Ctrl`+`H` (éditeur, console) | Rechercher / remplacer ; `Entrée` / `Maj`+`Entrée` (ou `F3`) passe au suivant / précédent, `Ctrl`+`Alt`+`Entrée` remplace tout |
| `Tab` / `Maj`+`Tab` (éditeur) | Indenter / désindenter les lignes touchées |
| `Alt`+clic / `Alt`+`Maj`+`↑` `↓` / `Ctrl`+`D` (éditeur, console) | Ajouter un curseur : au clic, sur la ligne voisine, à l'occurrence suivante ; `Alt`+`Maj`+glisser en trace une colonne, `Échap` revient à un seul |
| `S` | Réglages de la recipe ou du dataset, ou stockage de la sélection |
| `D` | Premières lignes du dataset |
| `V` | Variables du projet |
| `N` / `Maj`+`N` | Nouvelle recipe / nouveau dataset |
| `Maj`+clic / `Maj`+glisser | Ajouter ou enlever un objet de la sélection, ou du panneau ouvert |
| `Ctrl`+`Entrée` | Créer, depuis n'importe où dans le composeur |
| `B` / `Maj`+`B` / `Alt`+`B` | Construire (les trois portées) |
| `Suppr` | Supprimer l'objet ou la sélection |
| `F` / `R` | Ajuster à l'écran / recharger depuis DSS |
| `A` | Scénarios du projet |
| `H` | Changements récents |
| `T` / `Ctrl`+`,` | Thème (un cercle part du bouton et recouvre l'ancien thème) / réglages (le thème à l'ouverture se choisit dans les réglages) |
| `Échap` | Ferme le dernier panneau ouvert, puis l'avant-dernier, etc. ; sans rien d'ouvert, revient à l'accueil |
| `Alt`+`←` / `Alt`+`→` | Étape précédente / suivante : un projet, un objet |

## Les commandes

| Commande | Ce qu'elle fait |
| --- | --- |
| `dku` / `dku flow [projet[/objet]]` | Ouvre le flow, sur l'objet si on le nomme |
| `dku settings` | Ouvre les réglages |
| `dku serve` | Le serveur local seul, sans fenêtre |
| `dku init` | Écrit un `config.json` d'exemple |
| `dku instances` / `dku projects` | Liste les instances / les projets |
| `dku check` | Vérifie l'accès API et les droits |

Options communes : `-instance <nom>`, `-port <n>` (0 = port libre), `-browser`
(le navigateur par défaut plutôt qu'une fenêtre), `-chromium` (une fenêtre
Chromium plutôt que la fenêtre native).

---

## Où vivent vos clés

| | Windows | macOS / Linux |
| --- | --- | --- |
| Configuration | `%APPDATA%\dku\config.json` | `~/.config/dku/config.json` |
| Secrets | `%APPDATA%\dku\secrets.json` | `~/.config/dku/secrets.json` |

Les clés d'API **ne sont jamais écrites dans `config.json`** : elles vivent à
part, chiffrées par DPAPI sous Windows (donc liées à votre compte : le fichier
copié ailleurs est inutilisable). Ailleurs, il n'y a pas d'équivalent sans
dépendance et l'écran de réglages le dit franchement. `config.json` ne contient
donc que des URL et des rôles : il se partage sans caviardage.

Une variable d'environnement passe avant tout le reste, pour une clé le temps
d'une session : `DKU_DEV_API_KEY` pour l'instance `dev`. `DKU_CONFIG_DIR` change
de répertoire de configuration.

**Le serveur local** n'écoute que sur `127.0.0.1`, sur un port choisi par l'OS,
et exige un jeton de session tiré à chaque démarrage. Une page ouverte à côté
dans votre navigateur ne peut pas s'en servir pour parler à DSS en votre nom.

---

## Comment c'est fait

Un seul programme Go : il ouvre la fenêtre, sert sa propre page, parle à DSS.
**Tout le calcul est en Go ; la page peint.**

```mermaid
flowchart LR
    F["La page<br/>HTML · CSS · JavaScript<br/>elle dessine, elle ne calcule pas"]
    G["Le programme Go<br/>lit DSS, calcule la mise en page,<br/>compare"]
    D["Votre instance DSS"]
    F -- "/api/… en JSON" --> G
    G -- "cartes déjà placées" --> F
    G -- "API REST + clé" --> D
```

```
cmd/dku/          la CLI
internal/window/  la fenêtre : native, Chromium, navigateur
internal/dss/     tout ce qui parle à DSS
internal/layout/  la mise en page (Sugiyama)
internal/model/   le graphe interne
internal/ui/      le serveur local + le front (assets/)
internal/config/  instances, rôles, clés
cmd/dku-demo/     un DSS synthétique, pour travailler sans instance
```

**Travailler sans instance DSS** : le démo sert quatre projets complets, avec des
recipes SQL réelles, un historique de builds et deux instances qui divergent.

```sh
go build -o /tmp/demo ./cmd/dku-demo && /tmp/demo -port 7777
```

`-window '#project=SINISTRES'` l'ouvre dans la fenêtre native du client.

`./build-demo.sh` fabrique le démo à donner à quelqu'un qui n'a pas d'instance,
dans `dist-demo/` et sous les mêmes formes que `build.sh` (`.app.zip`, `.tar.gz`
avec son installeur, `.exe`) : d'un double-clic, il ouvre la fenêtre native sur un
port libre.

**Vérifier** :

```sh
gofmt -l .   # ne doit rien afficher
go vet ./...
go test ./...
```

Tout tourne hors ligne : aucun test n'a besoin d'une instance DSS.

---

## Bon à savoir

- Plusieurs endpoints utilisés ici (graphe de flow, zones, création de recipe…)
  sont appelés par le client Python de Dataiku mais **absents de la référence
  REST publiée**. Leur forme peut changer d'une version à l'autre ; `dku` renvoie
  les charges utiles telles quelles et ne construit jamais un corps d'écriture
  depuis une structure figée.
- Ce qui échoue sur un endpoint accessoire ne fait pas échouer le principal : des
  zones illisibles donnent un flow sans bandes, pas une erreur.
- `dku` n'écrit rien dans le terminal en marche normale : ce que la fenêtre fait
  (builds lancés, renommages, zones illisibles…) va dans le journal `dku.log`, à
  côté de `config.json`.
- Git / GitLab : la configuration et l'écran existent, le reste est à venir.

## Licence

© 2026 Mathieu Eplenier, tous droits réservés. Aucun usage, copie ou
distribution sans accord écrit de l'auteur : voir [`LICENSE`](LICENSE).
