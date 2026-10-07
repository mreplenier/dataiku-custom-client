# Conception — pourquoi dku est fait comme ça

> Ce fichier est la version longue : chaque choix, son pourquoi, et les pièges
> qui l'ont dicté. **Pour installer et utiliser `dku`, le [README](README.md)
> suffit** — il tient en une page.

Un client desktop pour DSS, écrit en Go, dont le seul objectif est que le flow
d'un gros projet reste fluide. Le pari : **tout le calcul se fait en Go, le
navigateur ne fait que peindre**.

Concrètement, le serveur local récupère le graphe via l'API publique DSS, en
calcule la mise en page complète (algorithme de Sugiyama : couches, réduction
des croisements, routage des arêtes longues) et envoie au front des coordonnées
**déjà finales**. Le renderer Canvas se contente de dessiner, avec culling,
batching par couleur et niveau de détail au zoom. C'est ce découpage qui fait
tenir plusieurs milliers de nœuds à 60 fps là où un moteur de layout côté
navigateur s'effondre.

L'interface s'ouvre dans une vraie fenêtre Windows (WebView2), ou dans le
navigateur par défaut partout ailleurs.

---

## Prérequis

- **Go 1.27 ou plus récent** — c'est la seule dépendance de build.
  Vérifiez avec `go version`.
- Rien d'autre : pas de Node, pas de bundler, pas de compilateur C. Le front est
  écrit en JavaScript natif et embarqué dans le binaire par `go:embed`.
- **Pour exécuter sous Windows** : le runtime *Edge WebView2*. Il est déjà là sur
  Windows 11 et sur les Windows 10 à jour. S'il manque, `dku` bascule tout seul
  sur le navigateur par défaut plutôt que d'échouer.

## Construire l'exécutable

### Sous Windows (le cas normal)

```bat
go build -ldflags="-s -w -H=windowsgui" -o dku.exe ./cmd/dku
```

Puis double-cliquez sur `dku.exe`, ou lancez-le depuis un terminal.

Les deux options de `-ldflags` comptent :

- `-s -w` retire les tables de debug — le binaire passe de 15 à 10 Mo.
- `-H=windowsgui` empêche la console noire d'apparaître à côté de la fenêtre au
  double-clic. Le binaire reste utilisable en ligne de commande : il rattache la
  console de son terminal parent quand il en a un, donc `dku projects` affiche
  bien sa sortie, et `dku projects > liste.txt` fonctionne aussi.

Sans ces options, un simple `go build ./cmd/dku` marche très bien pour tester.

### Depuis un Mac ou un Linux, pour Windows

Le code Windows n'utilise aucun C : la compilation croisée fonctionne
directement, sans toolchain supplémentaire.

```sh
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H=windowsgui" -o dist/dku.exe ./cmd/dku
```

Copiez le `.exe` produit sur la machine Windows, c'est tout — il est autonome.

### Pour macOS ou Linux

```sh
go build -o dku ./cmd/dku
```

Le binaire fonctionne, mais **sans fenêtre native** : macOS et Linux demandent du
cgo (Objective-C, GTK) pour un WebView, ce qui n'est pas dans le périmètre
aujourd'hui. `dku` ouvre donc l'interface dans votre navigateur par défaut. C'est
exactement le même front et la même API : seul le cadre de la fenêtre change.

## Ce que la fenêtre sait faire

**Le flow, avec ses zones.** Une zone n'est pas une indication sur l'endroit où
mettre les objets : c'est une partition que les auteurs du projet ont faite
exprès. Le layout la suit à la lettre, en trois temps — **chaque zone est
disposée seule, comme un petit flow**, les zones sont ensuite placées les unes
par rapport aux autres selon les dépendances qui les traversent, et ce qui passe
entre elles est tracé une fois. **Une colonne par rang dans le graphe des zones —
toujours une**, les zones d'une colonne empilées : les boîtes ne peuvent pas se
recouvrir, c'est une propriété du placement et pas une vérification faite après
coup.

Ce « toujours » est le point. L'axe horizontal ne veut dire qu'une chose : *ce qui
vient après quoi*. Deux zones côte à côte signifient donc que l'une alimente
l'autre, et rien d'autre. Un projet dont le premier étage compte quatorze zones
d'ingestion sort en bande haute, et c'est la bonne réponse : le découper en trois
colonnes le ferait tenir dans un écran au prix de la seule chose que l'image
disait. La carte du projet, en dézoomant, est ce qui répond à la taille.

Dans une zone, les objets qui n'ont aucun voisin *dans cette zone* sont une
extrémité d'un lien qui sort, et le sens dit où ils vont : ce que la zone importe
est rangé en bloc avant son flow, ce qu'elle exporte après. Sans ça, une zone qui
regroupe quarante tables lues ailleurs devient une colonne de quarante cartes.

Les dépendances qui traversent les zones ne sont **pas** tracées une par une. Un
projet réel en a des centaines et elles relient la même poignée de boîtes :
dessinées individuellement, elles enterrent le flow qu'elles traversent sans rien
répondre de plus qu'un trait unique. Il y a donc **un lien par paire de zones**,
fin et neutre — le graphe des zones est la forme du projet, pas son sujet. Le
lien réel réapparaît en pointillés dès qu'on sélectionne ou survole l'objet à
l'une de ses extrémités, et le lineage, lui, n'a jamais cessé de le connaître.

**Un dataset est une chose, une recipe est une opération.** Les dessiner de la
même façon revient à jeter la seule distinction sur laquelle un flow est bâti. Et
une recipe n'a presque rien à montrer d'elle-même : DSS la nomme
`compute_<sortie>`, donc sa carte dépense une largeur entière à répéter le nom du
dataset posé juste à côté. Ce qu'on veut savoir d'une recipe, c'est **quelle
opération** c'est — alors elle sort en puce compacte portant son type (`join`,
`python`, `group`), et une colonne qui ne contient que des recipes est d'autant
plus étroite. Son nom reste à un survol ou un clic. Sur le flow de démo, ça
raccourcit l'image de 12 %.

**Le projet comme carte.** En dézoomant, les cartes d'objets font quelques pixels
et ne disent plus rien : elles cessent d'être dessinées. Les boîtes de zone
restent exactement où elles sont, leur nom grandit et se complète de ce qu'elles
contiennent, et il reste une carte du projet et de ce qui circule entre ses
zones. Cliquer une zone l'ouvre. La bascule est un fondu, donc zoomer *résout* la
carte en flow au lieu d'en changer.

Un projet sans zones garde le layout en niveaux classique, et ses datasets sans
amont sont placés juste avant la recipe qui les lit plutôt qu'empilés à gauche.

**Les noms restent lisibles.** Un nom d'objet cesse de rétrécir à ~10 px : passé
ce seuil il garde sa taille au lieu de devenir une tache, et c'est le sous-titre
(le type de connexion, le type de recipe) qui cède la place. Les noms ne
disparaissent que quand il y en a plus de neuf cents à l'écran d'un coup — là où
ils se chevaucheraient de toute façon — et ce qui est survolé, sélectionné ou
allumé par une recherche garde alors son étiquette.

**Le lineage.** Sélectionner un objet allume son lineage (la touche `L` le
rallume après `Échap`) : tout ce qui n'est pas dedans s'efface. Le lineage suit
la sélection, donc cliquer d'objet en objet continue de répondre à la même
question. C'est l'union des deux parcours dirigés depuis l'objet — pas un
parcours du graphe non orienté, qui ramènerait tout ce qui partage un ancêtre.
Il est **toujours dans les deux sens** : l'amont seul et l'aval seul ont été
proposés puis retirés. C'était un troisième état à garder en tête pour une
question que personne ne posait isolément, et la moitié cachée était souvent
celle qui comptait. Le réglage de l'inspecteur ne dit donc plus que oui ou non
— `Aucun` ou `Amont et aval`.

Une isolation ne suspend pas le lineage. Elle l'a d'abord fait, au motif que le
sous-flow *est* déjà un lineage : mais l'entrée rallumait celui de l'objet de
départ et le premier clic l'éteignait, si bien qu'on perdait la réponse au moment
de poser la question suivante — « dans ces vingt objets, d'où vient celui-ci ».
Dans le sous-flow, une sélection allume donc son lineage comme ailleurs, et la
pastille nomme les deux : `Isolé · 21 objets · lineage de export_acpr`. Seul un
build posé sur le flow l'exclut, parce que ses états occupent déjà le premier
plan.

**La recherche de colonnes, et le lineage d'une colonne.** `:` dans la palette
cherche parmi les colonnes de tous les datasets du projet — une entrée par
*nom* de colonne et non par dataset, parce que ce que le flow peut montrer,
c'est les datasets qu'une colonne traverse, et c'est une réponse pour
`montant_prime`, pas sept. Choisir une entrée allume ces datasets, les cadre,
et l'inspecteur marque *quelle* colonne a répondu. L'index des schémas arrive
juste après le flow (voir « Les sortes qui coûtent une lecture ») ; si on tape
`:` avant, la palette affiche « Lecture des schémas… » plutôt que rien, parce
que « rien ne correspond » et « pas encore lu » sont deux réponses différentes.

**Cliquer sur une colonne dans l'inspecteur suit cette colonne à travers le
flow — en lisant les recipes.** Ce suivi se faisait autrefois **par nom** : un
dataset était sur le chemin si son schéma portait une colonne ainsi appelée. Il
le disait, et il s'arrêtait à chaque `client_id AS id` — c'est-à-dire à l'endroit
précis où l'on ouvre une piste pour comprendre.

Le serveur lit maintenant la requête de chaque recipe traversée et rend les
vrais sauts, renommages compris. **Ça s'affiche sur le flow, pas à côté** : sous
chaque carte allumée, le nom que la colonne porte *là*. On lit la piste en
suivant le chemin — `montant_prime` sur `quittances`, `score` sur
`sinistres_scores` — parce qu'une piste est un parcours, que les renommages ont
lieu *aux* sauts, et qu'une liste de trois cents pixels de large à côté du flow
est le mauvais endroit pour lire une route à travers un projet.

**Survoler une carte allumée donne l'étape en détail** : quelle recipe a écrit
cette colonne ici, à partir de quelles colonnes, et avec quelle expression —
colorée par le moteur de l'éditeur, parce qu'un fragment de recipe doit
ressembler à la recipe dont il vient.

```
score                                    LA CALCULE
via compute_sinistres_scores
  ROUND(100.0 * (s.score_brut - b.score_min)
        / NULLIF(b.score_max - b.score_min, 0), 1)
quittances.montant_sinistre · sinistres_garanties.date_survenance
```

Au survol plutôt qu'en permanence : une expression SQL ne tient pas sous une
carte de quatre-vingt-dix pixels, et un panneau toujours ouvert répéterait ce que
les cartes disent déjà. L'expression est affichée **une fois** avec ses sources
en dessous, et non une fois par source — une colonne de sortie a une expression
et peut lire plusieurs colonnes à travers elle ; la répéter faisait passer une
jointure pour trois calculs différents.

Le nom apparaît en **ambre** quand la recipe qui l'a produit l'a *calculé* plutôt
que recopié : « ca vient de montant, agrégé » n'est pas le même fait que « id
vient de client_id », et la piste garde la différence. Un dataset peut porter
plusieurs noms à la fois — une requête qui lit à la fois sa date et son montant
met deux de ses colonnes sur le même chemin — et ils sont tous affichés.

**Ce qu'elle sait lire** : `a`, `t.a`, `a AS b`, `*`, `t.*`, une expression sur
plusieurs colonnes, les CTE, et les sous-requêtes écrites dans le `FROM` — les
deux dernières comptent plus qu'il n'y paraît, puisqu'une requête écrite avec
`WITH` ne nomme aucune vraie table dans son `SELECT` final.

**Une requête qui ne nomme pas ses colonnes ne les a pas perdues.** Un `SELECT *`
porte la colonne sans l'écrire : la piste le traverse au lieu de s'y arrêter. Ce
qu'il reste à trancher, c'est de quelle entrée elle venait, et ce sont les
**schémas déclarés** qui le disent — une étoile sort les colonnes de ce qu'elle
lit, donc une entrée dont le schéma n'a pas cette colonne ne l'a pas produite.
`t.*` ne porte que son côté de la jointure. Quand plusieurs entrées la déclarent,
ou qu'aucun schéma ne tranche, **tous les chemins possibles sont montrés** et
l'étape le dit sur sa carte plutôt que d'en choisir un.

**Ce qu'elle refuse de deviner**, et c'est la moitié honnête de la
fonctionnalité : une colonne *nommée* sans préfixe dans une jointure de quatre
tables appartient à l'une d'elles, et choisir serait inventer. Chaque impasse
est donc affichée, avec son endroit et sa raison. La carte où ça s'arrête porte un `?`, et
une pastille « N impasses » ouvre la liste des raisons — une recipe qui n'est pas
du SQL, une colonne que la requête ne produit pas, une table qui ne correspond à
aucune entrée. **Une piste qui s'arrête sans dire où se lit
comme une piste qui s'arrête parce qu'il n'y avait plus rien.**

La difficulté n'est d'ailleurs pas le parcours, c'est le raccord entre deux
vocabulaires : une requête nomme des **tables**, un flow nomme des **datasets**,
et rien ne les relie que l'adresse du dataset — ce pour quoi le calcul lit aussi
le listing des datasets.

**L'éditeur de recipe.** Sur une recipe de code, `Éditer le code` (ou `E`) ouvre
le code dans un panneau, avec coloration syntaxique. Le SQL est reconnu par le
nom du type de recipe (tout ce qui contient `sql`, plus `hive` et `impala`), et à
défaut de type, d'après le code lui-même. Les autres langages à `#` (R, shell,
Scala) reçoivent au moins les chaînes, les commentaires et les nombres. Le badge
en haut du panneau affiche le type exact renvoyé par DSS. **Il n'y a pas de bouton Enregistrer : une pause dans la
frappe suffit.** Trois choses rendent ça tenable :

- la sauvegarde est débouncée, donc une rafale de frappe fait une version dans
  l'historique du projet, pas une par touche ;
- une sauvegarde qui ne changerait rien est refusée côté serveur, donc une touche
  et son annulation ne laissent aucune trace ;
- la pastille d'état ne se tait jamais : elle dit laquelle de « modifié »,
  « enregistrement » et « enregistré » est vraie.

**Ce qu'un éditeur fait des touches** (`codekeys.js`, dans l'éditeur comme dans
le compositeur) : une parenthèse, un crochet, une accolade ou un guillemet se
ferment en s'ouvrant, se retapent par-dessus, s'effacent par paires et
entourent une sélection au lieu de la remplacer ; `Entrée` garde l'indentation
et ouvre un bloc entre deux crochets ; `Ctrl`+`Maj`+`U` / `L` passent la
sélection en majuscules ou en minuscules (`Alt`+`U` / `L` aussi : sous Linux, IBus
et GTK prennent `Ctrl`+`Maj`+`U` pour la saisie Unicode avant que la page le voie). Deux limites tenues exprès : une
paire ne s'ouvre pas devant un mot (elle entourerait un rien qu'on n'a pas
voulu), et un guillemet ne s'ouvre pas collé à un mot — l'apostrophe de
« l'année » dans un commentaire n'est pas une chaîne. Tout passe par
`insertText`, la seule façon de modifier une zone de saisie sans perdre son
historique : `Ctrl`+`Z` défait une paire d'un coup, comme elle a été tapée.

Les crochets sont **colorés par profondeur**, trois couleurs à tour de rôle, et
la paire voisine du curseur est encadrée ; un crochet sans partenaire est
souligné en rouge — la parenthèse non fermée est l'erreur qu'on préfère voir
avant que la base ne la renvoie. Seuls les crochets hors chaînes et
commentaires comptent, puisque le découpage qui colore le reste les a déjà
mis à part. Seule la couleur change sur un crochet, rien qui prenne de la
largeur : la copie colorée doit rester glyphe pour glyphe sous la zone de
saisie. Quand le curseur bouge sans que le texte change, la copie n'est
redessinée que si un crochet est voisin de l'ancienne ou de la nouvelle
position.

**La complétion** propose les tables des entrées et leurs colonnes, typées.
Le serveur la calcule en lisant la recipe — les définitions des entrées, qu'il
lit de toute façon, donnent la table telle que la requête doit l'écrire
(qualifiée et entre guillemets, comme le brouillon du compositeur) et le
schéma déclaré — et la page ne fait que filtrer sous le curseur. Après un
qualificatif, seules les colonnes de cette table sont proposées : le
qualificatif est un nom de dataset ou de table, ou un alias lu dans les `FROM`
et `JOIN` du texte. C'est une lecture du texte, pas une analyse : un alias
qu'elle ne sait pas rattacher (celui d'une CTE, par exemple) fait proposer
toutes les colonnes plutôt que celles d'une table devinée. Une entrée sans
schéma déclaré n'offre que son nom.

**Formater ne change rien qu'une base lirait autrement.** Le formateur
(`dss/sqlformat.go`) découpe le SQL en jetons — chaînes, noms entre
guillemets, commentaires et variables DSS passent tels quels — et ne fait que
trois choses : la casse des mots du langage (réglage `Éditeur SQL` :
majuscules, minuscules, ou telle qu'écrite), les espaces en fin de ligne, les
tabulations. Les mots du langage sont insensibles à la casse partout ; un nom
entre guillemets ne l'est pas et n'est jamais touché, et un mot qui est aussi
un nom de colonne courant (`date`, `first`, `row`) est laissé comme il est
écrit, puisque sans analyse on ne sait pas lequel des deux il est. Remettre
les clauses à la ligne serait plus joli et a été écarté exprès : c'est là
qu'un formateur change le sens d'une requête, et une recipe est du code de
production. Le résultat est proposé, pas imposé — un bouton, puis `Ctrl`+`Z`.

**Les remarques** sont des lectures du texte (`LintSQL`) qui désignent une
ligne sans jamais la dire fausse : `JOIN` sans `ON` ni `USING` (un produit
cartésien), `NOT IN (SELECT …)` (aucune ligne dès qu'un `NULL` s'y trouve),
`UNION` sans `ALL` (un tri pour retirer des doublons, à choisir exprès),
`SELECT *` en sortie (le schéma suit les entrées sans qu'on le voie), un
`ORDER BY` final sans `LIMIT` (une table n'a pas d'ordre). Calculées sur le
texte que DSS tient, elles suivent les enregistrements comme les variables.

Ce qu'on lit est une **copie colorée posée derrière une zone de saisie
transparente**, et les deux ne tiennent ensemble que si elles partagent chaque
mesure : même police, même interlettrage, même remplissage. La copie est
*déplacée* et non défilée — la zone de saisie porte des barres de défilement, pas
la copie, donc les deux n'ont pas la même hauteur utile et le navigateur bloquait
la copie dix pixels avant le bas d'une longue recipe : en bas du fichier, chaque
glyphe se retrouvait sur la couleur de la ligne au-dessus.

**La sélection est dessinée par la page, comme dans VS Code** : un seul bloc,
fins de ligne et lignes vides comprises. Chromium ne peint la sélection d'une
zone de saisie que sous les glyphes ; une ligne vide n'en a aucun, et une
sélection qui en traversait une se lisait en îlots, comme si les lignes vides en
étaient exclues — alors que la copie les contenait. Styler `::selection` a
d'abord semblé suffire : le Chrome headless du dépôt peint alors les fins de
ligne, le WebView de l'utilisateur non. Ce qui dépend de la build du moteur ne se
corrige pas en CSS.

La sélection de la zone de saisie est donc rendue invisible, et une quatrième
couche la redessine derrière la copie colorée : un `<pre>` aux mêmes mesures,
le même texte à l'encre transparente, la partie sélectionnée sur fond violet et
un espace avant chaque fin de ligne sélectionnée — la largeur qu'une ligne vide
affiche. Le texte, pas des rectangles calculés : l'alignement tient par
construction, quelle que soit la taille de police du champ, tabulations
comprises. Les lignes avant la sélection sont écrites vides, puisque ça se
recalcule à chaque mouvement d'un glisser : le coût est celui de la sélection,
pas de la recipe. Elle vit dans `gutter.js` parce que chaque champ de code y
appelle déjà `markActive` partout où la sélection peut changer, et `moveGutter`
au défilement.

**Les lignes sont numérotées**, comme dans un éditeur de code. La gouttière est
une troisième couche du même texte, sur les mêmes mesures et déplacée de la même
façon ; elle s'élargit d'un caractère quand le nombre de lignes gagne un chiffre,
et elle ne se sélectionne pas avec le code — une recipe copiée avec un numéro
devant chaque ligne n'est plus une recipe. **Le numéro de la ligne où est le
curseur s'allume** : c'est le seul repère qui bouge pendant la frappe, et il
bouge dans la colonne qu'on ne lit pas, là où une bande en travers du code se
battrait avec les couleurs de syntaxe.

**La comparaison a la même gouttière, en deux colonnes** : ce fichier-ci d'abord,
l'autre instance ensuite. La première est exactement celle qu'on lisait dans le
code un clic plus tôt, la seconde dit où la même ligne se trouve là-bas — et une
ligne que l'un des deux côtés est seul à avoir n'est numérotée que de ce côté-là,
dans la couleur de sa marque. C'est comme ça que le décalage se lit : `12 | 11`,
puis `13 | 12`, dit qu'on a pris une ligne d'avance. Les numéros sont calculés en
Go avec le reste de la comparaison, les replis n'en portent pas (un repli n'est
une ligne d'aucun des deux fichiers), et un bandeau collé en haut rappelle quelle
colonne est quelle instance.

**Rien de tout ça ne défile latéralement.** Les numéros, la marque et le bandeau
restent collés au bord pendant que le code glisse dessous — une gouttière qui
part avec le texte n'est plus une gouttière — et chaque ligne est aussi large que
la plus large d'entre elles, sinon son fond vert ou rouge s'arrête là où sa
propre ligne finit et le diff se décolore au milieu du panneau. Deux détails qui
coûtent une ligne de CSS chacun et sans lesquels la vue ne tient pas dès qu'une
requête dépasse la largeur : le décalage d'un `position: sticky` se mesure depuis
la zone de défilement, pas depuis la marge du texte, et une ligne ne peut pas
connaître la largeur de ses voisines — leur parent commun, si.

**Et chaque côté est coloré dans sa propre langue.** Une recipe peut être en SQL
ici et en Python là-bas : c'est un écart courant entre deux instances, et c'est
précisément le cas où colorer tout le diff avec un seul des deux langages peint
la moitié des lignes dans une syntaxe qui n'est pas la leur.

**Comparer ce code à une autre instance**, sans rien lancer d'autre. Le sélecteur
`Code | Comparer` en tête du panneau lit la même recipe sur l'instance choisie et
affiche le diff **à la place du code** : les lignes ajoutées et retirées portent
un fond et une marque, la **coloration syntaxique est gardée** — c'est du SQL
qu'on lit, pas une liste de lignes — et les longues suites identiques sont
repliées en « … 28 lignes identiques ». Le pied de panneau dit contre quoi et
combien : « dev → prod · +4 ici, −2 là-bas · lecture seule ».

**La comparaison suit ce qu'on écrit.** Elle est relue à chaque enregistrement —
donc à chaque pause dans la frappe — et le panneau n'attend pas qu'on ferme la
recipe pour se mettre à jour. Une comparaison garde le texte dont elle est la
réponse : si le code a bougé depuis, le bouton relit au lieu de remontrer une
réponse périmée, y compris quand on clique avant que la sauvegarde ne soit
partie — elle part alors d'abord. Une relecture que personne n'a demandée et qui
échoue laisse en place la réponse précédente plutôt que de remplacer un diff par
une erreur sous un panneau qu'on ne regarde pas.

C'est ici et pas dans le panneau de comparaison, et pour trois raisons : la
question se pose sur une recipe qu'on est en train de lire, la réponse tient dans
la largeur du code plutôt que dans une boîte de 260 px, et **il n'y a rien à
activer** — deux lectures, contre deux par recipe du projet si la comparaison de
flow devait s'en charger. Quand plusieurs instances sont configurées, le bouton
ouvre la liste ; quand il n'y en a qu'une autre, il compare directement. Une
frappe en attente est enregistrée avant la lecture, sinon elle ressortirait comme
une différence avec l'autre instance, ce qu'elle n'est pas.

**Le schéma, comparé à une autre instance.** Le même geste que pour le code, sur
l'autre moitié de ce qu'est un dataset. Comparé **par nom et pas par position**,
et c'est toute la différence avec un diff ligne à ligne de deux listes : une
colonne déplacée n'est pas une colonne ajoutée et une colonne retirée, c'est la
même colonne ailleurs — et ça compte, parce qu'une recipe qui écrit en
`INSERT … SELECT *` alimente un schéma par position. Une colonne dont le type a
changé est une ligne qui le dit, pas deux lignes qui ne disent rien. Le type du
dataset et son adresse sont comparés avec : un schéma identique sur une table qui
n'est pas la même table n'est pas un schéma identique. Et un côté qui ne déclare
rien n'a pas perdu ses colonnes — il n'a jamais été construit, ce qui est dit.

**Le schéma de sortie.** Une recipe SQL écrit les colonnes que son `SELECT`
renvoie, et changer le `SELECT` met le dataset de sortie en décalage avec elle :
c'est la question que DSS pose lui-même après chaque enregistrement, et que ce
client ne posait pas du tout — le build lancé ensuite échouait sur un schéma dont
personne n'avait parlé. Après une sauvegarde, le panneau demande donc ce qu'il
faut en faire, colonne par colonne (`+ score`, `− segment`, `prime (int → double)`)
plutôt qu'en comptant : « 3 colonnes » se dit pareil qu'on en ajoute trois ou
qu'on en supprime trois, et une seule des deux fait hésiter. Rien n'est appliqué
sans réponse. Quand la table ne peut pas être modifiée sur place, DSS le dit et
un second bouton — nommé en toutes lettres, jamais le bouton principal — propose
de la recréer, ce qui vide les données déjà écrites.

Un build, lui, applique la mise à jour **sans poser la question** : on lance un build
parce qu'on veut le résultat, et l'oubli d'une réponse après la sauvegarde ne doit
pas le faire échouer. Seules les recettes qui écrivent les objets demandés sont
revues (jamais tout l'amont, qui écrirait dans des objets que personne n'a
nommés), et jamais en recréant la table : une mise à jour qui l'exigerait est
dite dans la notification et laissée, le build partant quand même.

L'écriture n'est possible que sur une instance `design`, et seulement pour les
recipes de code. Les recipes visuelles (join, group, prepare…) rangent un réglage
JSON dans le même champ : elles s'ouvrent en lecture seule, avec la raison
affichée. Les versions restent récupérables dans l'historique Git du projet DSS.

**Lancer un build.** L'inspecteur propose trois actions, et pas un mode à
choisir : ce sont trois quantités de calcul différentes, pas trois façons d'être
dans le même état.

| Action | Touche | Ce que DSS reçoit | Ce que ça fait |
| --- | --- | --- | --- |
| `Cet objet` | `B` | `NON_RECURSIVE_FORCED_BUILD` | reconstruit l'objet seul, quel que soit l'état de ses entrées |
| `Ce qui manque` | `Maj` + `B` | `RECURSIVE_BUILD` | remonte l'amont et construit ce qui manque ou a vieilli |
| `Tout l'amont` | `Alt` + `B` | `RECURSIVE_FORCED_BUILD` | reconstruit tout l'amont, à jour ou non |

La touche nue fait le build le plus étroit, et les modificateurs l'élargissent :
une touche de plus, une quantité de calcul de plus. Les trois sont aussi dans le
menu contextuel d'un objet.

La dernière **s'arme avant de partir** : le premier clic (ou le premier `Alt`+`B`,
ou l'entrée `Tout reconstruire en amont…` du menu) transforme le bouton en
`Confirmer` et affiche ce qu'elle va faire, le second la lance, et l'armement
retombe au bout de quelques secondes. Sur un vrai projet
elle peut tourner des heures ; une modale serait plus lourde que ce qu'elle
protège, et aucune confirmation ferait de la plus grosse dépense de la fenêtre
son geste le plus facile.

Le build est suivi ensuite : la pastille de la barre du haut compte les jobs en
cours, et le panneau d'un job donne son état, sa **portée** — laquelle des trois
a été envoyée — et ses étapes, une par recipe traversée, remises dans l'ordre
d'exécution en les recollant sur le flow. Si une portée « tout l'amont » ne fait
qu'une seule étape, c'est là que ça se voit.

**Les étapes sont cherchées, pas lues à une adresse fixe.** Selon la version, DSS
les met au premier niveau de la réponse, sous `globalState` ou sous `baseStatus`,
sous forme de dictionnaire ou de liste, et chaque étape nomme ce qu'elle écrit
d'une demi-douzaine de façons — un nom nu, ou une référence portant projet, type
et identifiant. La réponse est donc parcourue à la recherche de ce qui s'appelle
« activities », plutôt que lue à un chemin qu'il aurait fallu deviner : c'est ce
qui faisait qu'un build récursif revenait en barre à zéro, sans rien dessous. Un
objet construit dans un autre projet est ramené au nom que le flow lui donne
(`PROJET.objet`), sans quoi son étape ne tombe sur aucune carte.

Et le nom qu'une étape donne à ce qu'elle écrit est **rapproché du flow affiché**
avant d'être posé dessus : un job dit `SPIDER.clients` là où le graphe dit
`clients`, et les deux orthographes n'ont pas à s'accorder. Sans ce raccord,
chaque étape tombe à côté de toutes les cartes — rien ne s'allume pendant que le
build traverse le projet, et le bouton `Voir sur le flow` n'apparaît jamais,
puisqu'il n'apparaît qu'une fois une étape posée. Une étape qui ne correspond à
rien garde le nom que DSS lui a donné : c'est peut-être un objet que ce flow ne
contient pas, et la renommer vers un objet absent ne ferait que le cacher.

Et quand il n'y a rien à lire, c'est dit à l'endroit où ça s'arrête : « DSS n'a
pas détaillé ce build en étapes : seul son état est suivi. La réponse ne portait
que : baseStatus, globalState. » Une liste vide et un build qui n'a pas démarré
se ressemblent trop pour qu'on laisse le panneau choisir pour vous.

**Un build en échec dit pourquoi.** Le panneau du job, la ligne de la liste et
le toast portent l'erreur, parce que « en échec » sans la raison renvoyait vers
la page du job dans DSS — c'est-à-dire vers l'ancien client, pour la seule
question qu'on se pose à ce moment-là. Deux sources, dans cet ordre :

- **le message que DSS attache à l'étape en échec**, quand la réponse du job en
  porte un. Aucun champ n'est documenté ; `firstFailure`, `failure`, `error` et
  `errorMessage` sont lus, en chaîne ou en objet, et `ZZProbeJob` sur un build
  raté dit lequel une version remplit ;
- **sinon, la fin du log de cette étape** — `/jobs/{id}/log/?activity=…`, qui
  est, lui, dans la référence publiée et marche donc partout. Le message est
  alors la dernière ligne qui *ressemble* à une erreur (`[ERROR]`, une exception,
  un `Caused by:`), avec les lignes qui la prolongent : Snowflake dit « SQL
  compilation error » sur la première et « invalid identifier » sur la suivante,
  et c'est la seconde qui répond.

Ce choix de ligne est une lecture, pas une parole de DSS, et le panneau le dit
sous le message (« Dernière ligne du log qui ressemble à une erreur »), avec les
quarante dernières lignes du log en dessous, ouvertes sur leur fin. Un log sans
ligne d'erreur ne donne pas de message plutôt que sa dernière ligne, qui est
aussi souvent un « finished » qu'autre chose ; un log illisible est dit tel quel.
Le log n'est lu qu'une fois, par le relevé qui trouve le job en échec — la
fenêtre cesse de l'interroger ensuite — et jamais pendant qu'il tourne.

**La pastille dit comment a fini le dernier build**, pas combien ont échoué dans
la liste. Elle comptait les échecs encore affichés : un build corrigé et relancé
avec succès laissait la pastille rouge jusqu'à ce qu'on vide la liste, alors que
la question qu'elle sert est « est-ce que ce que je viens de lancer a marché ».

Un job terminé propose `Relancer` : les mêmes objets, la même portée, le même
projet. Les objets relancés sont ceux qui avaient été *demandés*, pas ceux que le
job a réussi à écrire — c'est la même question reposée, ce qui est précisément ce
qu'on attend après un échec. Le bouton n'apparaît pas tant que le job tourne :
relancer un build en cours mettrait deux builds des mêmes objets sur l'instance.

**Les réglages d'un dataset.** `Réglages` dans l'inspecteur (ou la touche `S`)
ouvre, à la place de l'éditeur et avec la même géométrie, ce qu'un dataset *est* :
où il vit, sa description, ses tags, et le schéma qu'il déclare — celui-ci en
lecture, puisque c'est la recipe en amont qui l'écrit.

**Les champs d'adresse sont lus sur le dataset, pas écrits en dur.** Ce qui
localise une table n'est pas le même d'une connexion à l'autre : un dataset
Snowflake, c'est une connexion, une base (`catalog`), un schéma et une table ; un
dataset PostgreSQL n'a pas de base ; un dataset fichier a un chemin et pas de
table du tout ; sur S3 c'est un bucket et un préfixe. Le panneau affiche donc les
champs que la définition porte réellement, dans l'ordre de l'adresse — du plus
large au plus précis — et **n'en écrit aucun qui n'existait pas** : une requête
qui demanderait une table sur un dataset qui n'en a pas est ignorée plutôt que
d'inventer un réglage. Le champ Connexion propose les connexions que le projet
utilise déjà, lues sur ses propres datasets : la liste des connexions de
l'instance est réservée aux administrateurs, et un dataset qu'on redirige va
presque toujours vers une connexion déjà en place.

Deux choix à connaître :

- **Rien ne part tout seul.** Contrairement à l'éditeur de code, ce panneau a un
  bouton `Enregistrer`. Une demi-connexion, c'est un dataset qui ne pointe nulle
  part ; ce n'est pas une frappe qu'on annule d'une touche.
- **Renommer est une action à part**, avec son propre bouton. DSS réécrit toutes
  les recipes qui lisent ou écrivent le dataset : un champ texte qui ferait ça en
  perdant le focus serait un champ texte qui réorganise un projet. Le flow est
  rechargé ensuite, parce que tous les identifiants qui nommaient l'objet
  viennent de changer.

Comme le build et l'éditeur, les deux ne sont proposés que sur une instance
`design` et sur un objet du projet courant : un dataset d'un autre projet se
modifie depuis là-bas.

**Créer, en corrigeant une proposition plutôt qu'en remplissant un formulaire.**
Dans DSS, une nouvelle recipe se paie en quatre boîtes de dialogue — un type, une
entrée, une sortie, une connexion — et débouche sur un éditeur vide, c'est-à-dire
à l'endroit où le travail commence. Or les quatre réponses sont déjà lisibles sur
le flow qui est à l'écran au moment où on demande la recipe.

Le composeur (`N`, ou le clic droit) n'en pose donc aucune. Il s'ouvre avec la
sélection en entrée, la sortie **déjà nommée**, **déjà adressée** sur la connexion
où ce projet calcule, et une **requête déjà écrite** sur les vraies colonnes des
entrées. Tout est modifiable ; le panneau est là pour être corrigé, pas rempli.

Avec **plusieurs objets sélectionnés**, la sélection *est* la liste d'entrées :
tous ses datasets de ce projet, les recipes et les objets d'autres projets
laissés de côté. C'est le geste naturel d'une jointure — on montre ce qu'on
veut réunir, puis on demande la recipe — là où il fallait sinon partir d'un
dataset et ajouter les autres un à un au `Maj`+clic. `N`, le clic droit sur la
sélection et un bouton du panneau de sélection y mènent tous les trois.

Le brouillon est calculé en Go, pour la même raison que la mise en page : tout ce
qu'il lui faut — les colonnes de chaque dataset, les adresses, les habitudes du
projet — est à une requête de ce processus et à plusieurs allers-retours de la
page. Concrètement il répond :

- **Où ça va.** La connexion la plus utilisée par les datasets que le projet
  *calcule*, et non celle d'où les entrées sont lues : lire six systèmes sources
  et écrire un entrepôt est le cas ordinaire, et proposer la source reviendrait à
  proposer d'écrire dans la base de quelqu'un d'autre. Le catalogue et le schéma
  sont recopiés d'un voisin, et **la table prend l'orthographe des voisines** —
  un entrepôt écrit en majuscules garde ses majuscules.
- **Comment ça s'appelle.** `<entrée>_prepared` sur une entrée, `<entrée>_joined`
  sur plusieurs, et jamais un nom déjà pris.
- **Ce que ça fait.** Un `SELECT` des colonnes déclarées, qui nomme les vraies
  tables qualifiées (`"ANALYTICS"."DKU"."CLIENTS"`), avec un `LEFT JOIN` par
  entrée supplémentaire sur la colonne que les deux partagent — un identifiant
  d'abord, puisque deux tables qui partagent `date_maj` partagent une coïncidence
  et deux tables qui partagent `contrat_id` partagent un contrat. Si les entrées
  ne sont pas des tables (des fichiers, du S3), c'est une recipe Python avec ses
  `get_dataframe()` et son `write_with_schema()`.
- **Ce qu'il a dû deviner**, dit en toutes lettres en bas du panneau : une clé de
  jointure inventée, un dataset qui ne déclare aucune colonne. Le brouillon ne
  fait jamais semblant d'être sûr.

**Les entrées d'une recipe existante se changent sur place.** Le serveur relit
la recipe et ne touche qu'à son bloc `inputs` : une entrée ajoutée va dans le
rôle `main` et prend la forme d'une entrée déjà là (ses champs recopiés, ses
dépendances de partition vidées — elles décrivaient la voisine, pas elle). Trois
refus, avant d'écrire : retirer la dernière entrée, lire sa propre sortie, et
lire quelque chose en aval — vérifié sur le graphe, parce qu'une boucle dans un
flow ne se voit qu'au build. Le code n'est jamais réécrit : ajouter une table
à une requête est une décision sur la requête. Le panneau dit seulement, en
lisant le texte, si le nom d'une entrée ajoutée n'y apparaît pas, ou si celui
d'une entrée retirée y apparaît encore — une lecture, et dite comme telle.
Retirer arme d'abord : le code lit peut-être encore ce qu'on retire.

**Le premier dataset d'un projet se copie ailleurs.** La règle — une définition
neuve est la copie d'une définition qui marche sur la connexion visée — laissait
le premier dataset d'un projet sans rien à copier, et le compositeur refusait.
Or une définition qui marche sur une connexion marche quel que soit le projet
qui la tient : le modèle est donc cherché dans les autres projets de
l'instance (trente au plus, lus ensemble ; un projet illisible est sauté), et la
définition copiée y est nettoyée exactement comme une voisine. La règle tient,
un niveau plus haut ; elle ne refuse plus que quand l'instance entière n'a rien
sur cette connexion. Et le formulaire suit la connexion choisie : changer de
connexion redemande le brouillon pour celle-là, parce que les champs d'une
table ne sont pas ceux d'un fichier. Le démo a un projet vide, `NOUVEAU`, pour
le voir.

**La sortie peut être un dataset qui existe déjà.** Une recipe écrit aussi bien
dans une table déjà déclarée que dans une qu'elle crée — remplir une table
préparée à l'avance, ou remplacer la recipe qui l'écrivait — et un client
incapable de faire ça est un client qu'on quitte à mi-chemin. Le champ `Nom`
propose donc les datasets du projet : en nommer un bascule le panneau, qui le dit
(« ref_tarifs existe déjà : cette recipe l'écrira ») et **retire les champs
d'adresse**, puisqu'ils appartiennent à un dataset que ce panneau ne crée pas.
Côté DSS, la première moitié de l'opération devient une lecture : rien n'est créé
et, surtout, **rien n'est réécrit** — pas même l'adresse, sans quoi « écris dans
cette table » deviendrait un enregistrement que personne n'a demandé.

Un cas est arrêté avant l'envoi : DSS ne donne qu'un seul producteur à un
dataset, donc nommer une sortie **déjà écrite** par une autre recipe est refusé
sur place, en nommant la recipe en question, plutôt qu'après avoir écrit le code.

Le nom de la recipe suit celui de la sortie (`compute_<sortie>`, la convention de
DSS) — l'en-tête du SQL compris, tant qu'on n'a pas touché au code.

Ajouter une entrée (`Maj` + clic sur le flow, ou la croix d'une puce pour
l'enlever) **réécrit la proposition** — sauf les champs auxquels on a déjà touché.
Un champ édité est acquis : c'est toute la règle, et c'est ce qui permet de
redessiner la requête à chaque entrée ajoutée sans jamais détruire ce qui vient
d'être tapé.

**Et ça naît dans la zone de ses entrées.** Le cadre de la zone s'agrandit pour
tenir les objets en pointillés, et la création les y range vraiment — sans quoi
le dessin serait une promesse que rien ne tient. La condition : que toutes les
entrées soient d'accord sur une zone. Deux entrées de deux zones ne disent rien
de l'endroit où leur sortie va, alors rien n'est avancé et DSS range comme il
range d'habitude. Et si le rangement échoue alors que la création a marché, c'est
dit — l'objet existe, il est juste dans la zone par défaut, et c'est une
meilleure réponse que d'échouer le tout ou de laisser le flow se redessiner
ailleurs que là où on l'attendait.

**Et ça se voit sur le flow avant d'exister.** Pendant que le composeur est
ouvert, la sortie et la recipe sont dessinées en pointillés à l'endroit où elles
vont atterrir, reliées à leurs entrées, glissées vers le bas jusqu'à une place
libre. Quand la sortie existe déjà, elle n'est pas redessinée : le trait va
jusqu'à la carte qui est là, ce qui est justement la réponse à la question posée
— c'est *cette* table qui va être écrite. Lire « sinistres_joined, sur snowflake_prod » dans un formulaire ne dit
rien de la justesse du geste ; voir la carte se poser deux colonnes à droite des
deux tables qu'elle lit, dans leur zone, répond avant que quoi que ce soit n'ait
été écrit dans DSS.

L'écart d'une colonne se lit sur le flow plutôt que d'être écrit en dur, et il
se lit sur **le plus court** des liens de la zone des entrées. La première
version prenait le premier lien trouvé : sur un projet zoné, c'était souvent un
lien qui sort de sa zone, long de toute la distance entre deux cadres, et la
recipe fantôme atterrissait à l'autre bout de la zone, le cadre étiré pour la
suivre. Un lien qui saute des couches mesure plusieurs écarts, et une zone trop
petite pour son cadre est posée avec ses colonnes écartées — d'où le minimum, et
d'où la zone d'abord.

Encore faut-il que la carte soit à l'écran. Une colonne à droite de la
sélection, c'est souvent sous le panneau qui vient de s'ouvrir, et depuis la
carte des zones ce sont des points. La première proposition est donc **cadrée** :
les entrées et les fantômes ramenés dans la partie libre du canvas, à une taille
lisible, et rien ne bouge si tout y est déjà. Les suivantes ne le sont pas —
elles répondent à une frappe ou à un Maj+clic, et déplacer la vue sous la main
qui tape un nom ou choisit des cartes lui reprendrait le canvas.

Le brouillon est demandé **avant** d'ouvrir le panneau, et attendu 400 ms au
plus. Le formulaire est ajusté à son contenu et c'est le brouillon qui le
remplit — l'adresse seule fait quatre champs : ouvert d'abord et rempli
ensuite, le morphisme partait de l'inspecteur vers un formulaire court, puis
le panneau sautait de 200 px quand la réponse arrivait.

L'onglet `Dataset` du même panneau crée l'autre chose qu'on crée : une table que
le projet ne calcule pas. Même construction d'adresse, et la table suit le nom
tant qu'on ne l'a pas corrigée — un dataset `clients_scores` dont la table
s'appelle encore autre chose parce que le brouillon l'avait proposée avant le
renommage est le genre d'écart que personne ne remarque pendant un an.

**Comment c'est écrit dans DSS.** Une création est deux appels, dans cet ordre :
la sortie, puis la recipe qui l'écrit — DSS refuse une recipe qui pointe vers
rien, alors qu'un dataset que personne n'écrit n'est qu'un dataset vide. Si le
second échoue, le premier reste, visible sur le flow, et le message dit
laquelle des deux moitiés a eu lieu.

Surtout, **une nouvelle définition de dataset est la copie d'une définition qui
marche déjà sur cette connexion**, avec l'identité, l'historique et les données
retirés — le nom, la description, les tags, le `versionTag`, les colonnes, le
partitionnement, les sondes de métriques. C'est la même règle que partout
ailleurs ici (*ce qu'on écrit est ce qu'une lecture a rendu*), et c'est ce qui
fait qu'un dataset créé est correct sur les connecteurs que ce client ne connaît
pas : une définition DSS fait trente champs, la plupart spécifiques à un
connecteur, et un client qui en inventerait une à partir d'une structure de
quatre champs écrirait un dataset qui marche là où il a été testé et nulle part
ailleurs. Quand il n'y a rien à copier — le premier dataset d'un projet sur une
connexion — la création le **refuse et le dit**, plutôt que de poster une
définition inventée.

**Supprimer, en voyant d'abord ce que ça veut dire.** C'est la seule action de
cette fenêtre qui ne se rattrape pas, et la seule dont les conséquences touchent
des objets que personne n'a nommés. D'où un panneau (`Suppr`, ou `Supprimer` dans
l'inspecteur, ou le menu) plutôt qu'une modale « êtes-vous sûr » : la réponse
honnête à cette question tient en trois listes que personne n'a encore vues.

- **Ce qui part.** Supprimer un dataset n'est jamais seulement ça : la recipe qui
  l'écrit se retrouverait sans sortie, et DSS ne sait pas ouvrir une recipe sans
  sortie. Elle est donc emportée avec — et la ligne dit pourquoi, pour que le
  panneau n'ait pas l'air d'avoir ajouté quelque chose de son propre chef.
- **Ce qui casse.** Les recipes qui *lisent* ce qui part sont listées et **ne sont
  pas supprimées**. C'est le bon comportement — une recipe est le code de
  quelqu'un — et c'est surtout ce qu'il vaut mieux savoir avant qu'après :
  c'est ainsi qu'une suppression dans un coin du projet arrête un build dans un
  autre.
- **Ce qui n'aura plus de producteur**, quand on supprime une recipe sans sa
  sortie. Ce n'est pas une erreur : le dataset garde ses données, et c'est
  parfois exactement le but.

Les trois listes sont aussi **sur le flow** : ce qui part est teinté en rouge et
bordé de pointillés, ce qui casse est teinté en ambre. Le panneau donne des noms,
le flow dit *où*.

**Les données sont une question à part.** Un dataset *managed* possède sa table :
supprimer la définition seule laisse une table que plus personne ne voit depuis
DSS. Le panneau propose donc les deux, explicitement — garder les tables, ou les
supprimer avec l'objet, en les nommant (`ANALYTICS.DKU.SINISTRES_SCORES`). Et il
ne le propose **que** pour un dataset managed : lâcher la table d'un dataset qui
ne fait que *lire* celle de quelqu'un d'autre détruirait des données que ce projet
ne possède pas. Le refus est aussi dans le serveur, pas seulement dans le
panneau — une requête peut arriver sans lui.

Le bouton **s'arme** avant de partir, comme celui du rebuild complet, et pour la
même raison poussée d'un cran : là-bas une erreur coûte une heure de calcul, ici
elle coûte une table. Le premier appui écrit ce qui va se passer, le second le
fait, et l'armement retombe au bout de quelques secondes.

`Maj` + clic sur le flow ajoute ou retire un objet de la suppression, et le plan
est **recalculé à chaque fois** : les conséquences de supprimer deux objets ne
sont pas celles de supprimer chacun d'eux, puisque l'un peut être ce que l'autre
aurait cassé.

**Changer un objet de zone.** Une zone n'est pas une indication de mise en page,
c'est une partition que les auteurs du projet ont faite exprès, et le layout la
suit à la lettre — donc un objet rangé dans la mauvaise zone est disposé avec un
travail qui n'est pas le sien, et la dépendance qui compte est reléguée à un
trait fin entre deux boîtes. Le corriger tient en un geste :

- le sélecteur **Zone** de l'inspecteur, là où on est déjà en train de regarder
  l'objet. Il liste les zones du projet et `Nouvelle zone…`, qui crée la zone et
  y déplace l'objet dans la foulée — le moment où l'on décide que deux moitiés
  d'un flow sont deux choses est le moment où l'on veut en sortir une ;
- le **menu contextuel**, avec une entrée `Changer de zone…` — une entrée, pas
  une liste : les zones d'un vrai projet font une dizaine de lignes, et un clic
  droit qui répond par une dizaine de lignes est un clic droit qu'il faut lire.
  Elle pose le curseur sur le sélecteur ci-dessus plutôt que d'en ouvrir une
  copie ailleurs.

**Modifier une zone.** Renommer, recolorer, supprimer : la zone s'ouvre dans
l'inspecteur, par un clic droit sur la partie vide de sa boîte ou par `Modifier`
à côté de la zone d'un objet. Trois choix l'ont façonnée :

- **Enregistré sur demande**, comme les réglages d'un dataset : un nom à moitié
  tapé n'est pas un nom, et une zone renommée à chaque frappe referait la mise en
  page à chaque frappe (un nom plus long élargit la boîte).
- **Le round-trip** : la zone est relue au moment d'écrire, et seuls le nom et la
  couleur y sont remplacés. Le démo en porte un champ que rien ici ne lit
  (`position`) et refuse une écriture qui l'aurait perdu.
- **Supprimer s'arme et dit la conséquence** : la zone disparaît, ses objets
  rejoignent la zone par défaut — ils ne sont pas supprimés, et c'est la phrase
  qu'il faut lire avant de confirmer. La zone par défaut ne se supprime pas : ses
  objets n'auraient nulle part où aller, et le serveur le refuse aussi.

**Une zone vide a sa boîte.** Une zone qu'on vient de créer ne contient rien,
et elle était écartée de la mise en page comme celles dont les objets ne sont
pas sur ce flow : on ne pouvait ni la voir exister, ni y glisser quoi que ce
soit. Les deux cas se distinguent à la lecture des zones — l'une n'a aucun
objet chez DSS, l'autre en a hors du graphe — et seule la première est gardée,
marquée `Empty`. Elle ne prend pas part à l'arrangement : un rang dans la carte
est une place dans l'ordre où le travail circule, et elle n'a aucun lien pour
le gagner. Elle se range donc sur une étagère **sous** les autres, à la taille
minimale, avec un contour en pointillés — posée au bout d'une rangée de
colonnes, elle se serait lue comme l'aval de la dernière. Un lineage isolé ne
la montre pas : elle n'est sur aucun chemin.

**Une zone se sélectionne à tout zoom**, pas seulement sur la carte : dans le
flow, un clic sur son titre ou sur la partie vide de sa boîte la sélectionne,
comme le cadre d'un éditeur de dessin. Le prix est connu : sur un projet zoné,
presque tout le vide du canvas est dans une zone, et un clic dans le vide
sélectionne donc la zone au lieu de tout désélectionner — `Échap`, ou un clic
hors des zones, le fait. Le curseur ne change que sur le titre : une main sur
tout le canvas ne dirait plus rien.

**Une zone sélectionnée allume son lineage**, comme un objet sélectionné : celui
de tout ce qu'elle contient (de toutes, pour plusieurs zones), le reste grisé, et
`L` ou le réglage du lineage s'y appliquent. Sur la carte, la
réponse reste une carte : d'ordinaire un lineage force l'affichage du flow —
c'est une question sur des objets —, mais celui-ci a été posé sur des zones, et
la carte y répond dans ses propres termes. Les zones qu'il atteint gardent leur
force, les autres s'estompent, les liens qu'il emprunte s'animent, et les
étiquettes de noms ne s'affichent pas : quarante noms posés sur les boîtes
enterreraient les boîtes.

**Le survol d'une zone suit trois règles**, faute de quoi il se battait avec la
sélection. Ce qui est sous le pointeur l'emporte sur ce qui est sélectionné — une
zone sélectionnée figeait ses liens et le survol des autres ne disait plus rien.
Un lineage allumé l'emporte sur les deux : c'est la réponse à l'écran, et y
ajouter tous les liens d'une zone dessinait des chemins qu'il ne prend pas ; les cartes
font pareil, leur survol ne change aucun trait pendant qu'un lineage est allumé.
Et dans le flow, le pointeur ne fait que souligner le bord de la boîte que le
clic sélectionnerait : des liens qui se mettraient à défiler à chaque mouvement
de souris à travers le canvas seraient du bruit.

**Sur la carte, les zones se sélectionnent comme les cartes.** Assez loin, le
flow n'est plus que ses boîtes, et c'est là qu'on réorganise un projet : un clic
sélectionne une zone (et l'ouvre dans l'inspecteur), `Maj`+clic et `Maj`+glisser
en sélectionnent plusieurs, avec les mêmes gestes que pour les objets et le même
trait accent. Plusieurs zones se recolorent ensemble, voient leurs objets
sélectionnés ensemble, se suppriment ensemble ; un **nom** ne se donne qu'à une
zone à la fois — deux zones du même nom sont deux boîtes qu'on ne distingue plus,
et le serveur le refuse. Le serveur traite les zones une à une et s'arrête à la
première qui échoue en disant combien sont passées avant : DSS n'a rien de
transactionnel à offrir, et annoncer l'échec d'un lot dont la moitié est passée
serait la mauvaise réponse. La sélection de zones et celle d'objets ne coexistent
pas : l'inspecteur montre l'une ou l'autre.

**Un rechargement ramène là où on était.** Renommer une zone, déplacer des
objets, finir un build, `R` : chacun recharge le flow depuis DSS, parce que la
mise en page a changé. Le recharger en l'ajustant à l'écran renvoyait pourtant
chaque fois à la vue d'ensemble, loin de ce qu'on venait de modifier. Un
rechargement du même projet garde donc l'échelle, et garde **à la même place à
l'écran** ce qu'on regardait : les zones sélectionnées, l'objet sélectionné, le
premier d'une sélection multiple — à défaut, l'objet le plus proche du centre.
C'est l'objet qu'on suit, pas les coordonnées : un nom plus long élargit sa
boîte et la mise en page se décale, et des coordonnées gardées telles quelles
poseraient la vue à côté. Ouvrir un autre projet, lui, ajuste à l'écran.

« Sélectionner ses objets » passe le contenu de la zone à la sélection multiple :
le déplacer ailleurs, le construire ou le supprimer est déjà son travail, et rien
n'est refait ici. La palette de couleurs est celle dont les zones neuves sont
colorées, envoyée par le serveur avec le flow plutôt que recopiée dans la page.

Une zone créée d'ici porte **toujours une couleur** : une vraie instance refuse
la création sans elle (« Required field 'color' is missing »), ce que le démo
acceptait et que seule une instance réelle a dit. La couleur est la première
d'une courte palette qu'aucune zone du projet ne porte encore — la première étant
celle que le client Python envoie par défaut —, pour que deux boîtes voisines se
distinguent. Le démo refuse désormais lui aussi une zone sans couleur.

DSS tient un objet dans exactement une zone, donc le déplacement est un ajout :
poser l'objet dans une zone est ce qui le sort de la précédente. Le flow est
rechargé ensuite, parce que changer un objet de zone change toute la mise en
page — chaque zone est disposée seule, puis placée par rapport aux autres.

**Agir sur plusieurs objets à la fois.** Un vrai projet se réorganise par
lots : douze tables rangées dans la zone qu'on vient de créer pour elles, les
huit datasets d'une étude abandonnée supprimés ensemble, une branche entière
reconstruite après la correction d'une source. Un objet à la fois, chacun de ces
gestes fait douze allers-retours par les mêmes trois contrôles — et c'est après
le cinquième que l'erreur arrive.

La sélection se fait sur le canvas, avec la touche qui y ajoutait déjà un objet
au panneau ouvert : `Maj`+clic ajoute ou retire une carte, `Maj`+glisser en
encadre plusieurs (une carte que le cadre *touche* est prise : une longue carte à
moitié dedans était visée, et un cadre qui doit l'avaler entière est un cadre
qu'on trace deux fois). Ou elle se prend toute faite dans ce que le flow a
allumé — un filtre, un lineage, les objets d'un scénario — : le chemin vers
« tous les datasets de cette étude » est de les trouver d'abord. Elle ne prend
aucun canal au premier plan du graphe : c'est une sélection, dessinée comme la
sélection d'un objet, pas un ensemble allumé. Un clic simple la termine, comme
dans n'importe quel éditeur ; un clic droit sur l'une de ses cartes, non — le
menu parle alors de toute la sélection. Et elle allume ce qu'allume la sélection d'un
objet : le lineage **de tous à la fois** — l'union des amonts et des avals —, le reste du flow grisé. Une sélection de plusieurs qui ne
grisait rien se lisait comme un autre mode, alors que c'est la même question
posée sur plus d'objets.

Chaque action garde la règle qu'elle a pour un objet, à l'échelle du lot :

- **La zone montre un plan avant d'agir.** Déplacer un objet n'en a pas besoin —
  l'objet à l'écran *est* le plan —, déplacer quarante objets si : certains y
  sont déjà, d'autres appartiennent à un autre projet, et les zones qu'ils
  quittent font partie de ce qu'on décide. Le plan est calculé en Go
  (`PlanZoneMove`, pur, à partir du graphe qui connaît déjà la zone de chaque
  objet) et dit ce qui part et d'où, groupé par zone quittée — « 5 depuis
  Collecte » est ce qu'on vérifie, quarante noms non —, ce qui y est déjà, et ce
  qui reste avec sa raison. Le bouton déplace exactement ce que le plan a nommé.
  Une « nouvelle » zone dont le nom est déjà pris est la zone existante, et le
  plan le dit plutôt que d'en créer une seconde du même nom.
- **Le build s'arme, quelle que soit sa portée.** Un objet reconstruit « de
  force » s'arme parce que ça peut coûter une heure ; vingt objets en « ce qui
  manque » peuvent coûter la même chose. Et c'est **un seul job** : c'est ainsi
  que DSS construit plusieurs choses, et un lot revenu en vingt jobs ne se
  suivrait ni ne se relancerait comme la décision unique qu'il était.
- **La suppression ouvre son propre panneau** sur tout le lot, qui planifie et
  s'arme déjà : rien n'est réinventé pour le cas de plusieurs.
- **Le stockage se change sur un plan, comme la zone.** C'est le geste d'une
  migration : une connexion renommée par l'équipe plateforme, une étude passée du
  schéma bac à sable au schéma partagé, quarante tables pointées vers l'entrepôt
  de recette avant une campagne de tests. Il a son propre panneau plutôt qu'une
  section de l'inspecteur, parce que sa réponse est une ligne « avant → après »
  par champ et par dataset, et que quarante de ces lignes ne tiennent pas dans
  310 px. Le détail est plus bas, sous « Changer le stockage de plusieurs datasets ».

Les actions viennent **avant** la liste des objets dans l'inspecteur, et pas
après : une sélection de quarante objets repoussait sinon les actions sous le
pli, dans un panneau qui n'a qu'une zone qui défile.

**Changer le stockage de plusieurs datasets.** Le panneau s'ouvre sur ce que
le lot porte *maintenant* : chaque champ d'adresse qu'au moins un dataset a,
avec ses valeurs les plus fréquentes et sur combien de datasets il existe — un
schéma porté par trois datasets sur dix ne changera que sur ces trois, et
c'est écrit avant qu'on tape. Un champ qu'aucun n'a n'est pas proposé, pour la
même raison que dans le panneau d'un seul dataset.

Deux sortes de champs, parce qu'ils ne veulent pas dire la même chose à
l'échelle d'un lot. La connexion et les contenants — catalog, schéma, bucket —
sont partagés et se **remplacent en entier** : « ceux-là vont dans `dku_rec` ».
L'objet lui-même — une table, un chemin — est propre à chaque dataset, et
donner le même nom de table à quarante datasets n'est jamais ce qu'on veut : il
se change en **remplaçant un morceau** (`/sandbox/` par `/shared/`), qui est la
façon dont une telle migration s'écrit vraiment. Le serveur refuse l'autre
forme plutôt que de compter sur l'interface pour ne pas l'envoyer.

Le plan (`PlanStorage`, pur) se calcule sur le listing des datasets du projet,
qui est déjà lu et partagé : aucune lecture par dataset avant d'écrire. Il
range chaque dataset dans une de trois listes — ce qui change, champ par champ ;
ce qui reste, avec sa raison (« déjà ainsi », « pas de champ schéma dans sa
définition », « `/sandbox/` absent du chemin ») ; ce qui est refusé — et les
raisons identiques sont regroupées à l'écran, cinq noms pour une phrase, sans
jamais être repliées.

**Le type de la connexion est vérifié, parce que c'est l'erreur qui ne se voit
qu'au build.** Un dataset PostgreSQL posé sur une connexion Snowflake garde ses
paramètres PostgreSQL, son type et pas de catalog : DSS l'accepte et le premier
build échoue. Changer de type n'est pas un changement d'adresse, et ce panneau
le refuse en le disant. Ce qui sait le type d'une connexion, dans l'ordre :

1. les datasets du projet qui y sont déjà — un fait observé ;
2. ce que l'instance liste par `GET /connections/get-names?type=…`, demandé pour
   chaque type présent dans le lot. C'est la seule liste de connexions qui ne
   soit pas d'administrateur, mais certaines instances la refusent quand même :
   un refus veut dire « l'instance n'a rien dit », jamais « il n'y en a pas ».
   Une réponse vide aussi : le type demandé est celui d'un *dataset*, et
   quelques connecteurs l'orthographient autrement côté connexion (un dataset
   S3 est sur une connexion « EC2 ») ; un projet qui a un dataset de ce type a
   au moins une connexion de ce type, donc une liste vide ne peut vouloir dire
   que « l'orthographe a raté ». Une connexion listée sous *un autre* type du
   lot, elle, est connue — c'est ce qui refuse un dataset S3 qu'on enverrait sur
   une connexion PostgreSQL alors que rien ne répond pour S3.

Quand ni l'un ni l'autre ne dit rien, le changement **passe, avec une note** qui
dit que le type n'a pas été vérifié et ce que ça coûtera s'il est faux. Le
refuser serait bloquer une instance qui ne liste pas ses connexions ; l'accepter
en silence serait deviner.

Un dataset *managé* dont l'adresse change garde ses données à l'ancienne : la
note le dit, et le prochain build écrit à la nouvelle.

L'écriture ne fait que ce que le plan a nommé, et **relit chaque dataset** avant
de l'écrire : chaque champ doit encore valoir ce que le plan a vu, sinon ce
dataset est refusé entier (« modifié depuis le plan ») plutôt qu'écrasé ou à
moitié écrit. Les écritures partent ensemble, sous le plafond de concurrence du
client, et chacune dit comment elle s'est passée : DSS n'a rien de
transactionnel, et annoncer un échec du lot quand la moitié est passée serait
la mauvaise réponse. Si tout est passé, le panneau se ferme ; sinon il reste,
sur le flow rechargé, avec ce qui n'a pas été écrit et pourquoi.

Rien ne s'arme : le plan à l'écran est déjà la confirmation, comme pour la zone,
et ce qu'il fait se défait par le même panneau. `Maj`+clic ajoute ou retire un
objet du lot pendant que le panneau est ouvert — c'est pourquoi un clic sur le
canvas ne le ferme pas, comme la suppression et le compositeur. Un clic simple,
lui, termine la sélection, et le panneau part avec elle.

**Comparer le projet à une autre instance.** C'est la question qu'on se pose
avant chaque déploiement — *est-ce que ce qui tourne en prod est bien le projet
que j'ai sous les yeux ?* — et jusqu'ici elle se répondait en ouvrant deux
onglets, ce qui trouve le dataset manquant et rate celui dont le schéma a pris
une colonne en douce.

`Comparer`, à côté du sélecteur d'instance, liste les autres instances
configurées. La comparaison se lit à deux endroits :

- **le flow**, peint par le verdict : vert ce qui n'existe qu'ici, ambre ce qui
  diffère, et tout ce qui correspond — sur un projet sain, la quasi-totalité —
  s'efface, pour que le peu qui diffère ressorte ;
- **la liste**, sous le bouton, les écarts d'abord, avec pour chacun ce qui
  diffère **en toutes lettres** : « type sql_query ici, python sur prod »,
  « adresse snowflake_prod:ANALYTICS.DKU.SINISTRES_SCORES ici,
  snowflake_rec:… sur prod », « schéma différent : 1 de plus ici ». C'est aussi
  le seul endroit où peuvent apparaître les objets qui **n'existent que sur
  l'autre instance** : ils n'ont pas de carte sur ce flow, puisqu'ils n'en font
  pas partie.

Deux instantanés, **trois requêtes chacun** (le graphe, le listing des recipes
et celui des datasets), lancés **en parallèle** : ce sont deux machines, et les enchaîner
ferait attendre la somme de deux allers-retours pour rien. Sont comparés la
présence, le type de recipe, le schéma déclaré, l'adresse, et quelle recipe écrit
quoi. Un dataset qui ne déclare rien d'un côté n'est pas signalé comme ayant
perdu toutes ses colonnes : il n'a jamais été construit, c'est autre chose.

**Puis le code, en seconde passe.** C'est la moitié chère — deux requêtes par
recipe, lancées ensemble sous le plafond de concurrence du client — et c'est
pour ça que c'est une passe à part et pas un instantané. Mais ce n'est pas une
option : une requête modifiée ici et jamais déployée est **identique pour tout ce
que deux listings peuvent voir**, et c'est exactement l'écart que quelqu'un qui
compare avant un déploiement cherche. Une recipe dont le code diffère devient un
écart, avec de quoi juger en un coup d'œil — « code différent : +4 ici, −2
là-bas » — et rien de plus : le diff ligne à ligne reste dans l'éditeur, où on le
lit sur toute la largeur.

Ce que la passe n'a pas pu faire est dit : une recipe dont le code n'a pas pu
être lu d'un côté n'est jamais comptée comme identique, elle porte la raison sur
sa ligne ; et au-delà de 400 recipes de code, le reste n'est pas ouvert et le
panneau annonce combien. « Leur code correspond » et « leur code n'a jamais été
ouvert » se ressemblent trop pour qu'on laisse le silence répondre.

**Le type d'une recipe vient du listing, pas du graphe.** C'est la leçon de la
sonde (voir « Ce qu'une vraie instance répond ») appliquée tard : l'instantané
lisait le type sur le graphe, qui n'en porte aucun sur une vraie instance. Aucune
recipe n'y était donc reconnue comme du code, et la seconde passe ne comparait
rien — ni SQL ni Python —, sans le dire. Le démo typait son graphe et cachait le
défaut ; il le rend maintenant nu, comme une vraie instance, et une recipe Python
y a été modifiée côté prod pour que la comparaison ait du Python à trouver. Un
listing des recipes illisible est annoncé dans la note du panneau : sans lui,
aucun code n'est comparé.

**Et la liste se filtre par type.** Une rangée de boutons au-dessus — `Tout`,
`Datasets`, `Recipes`, et ce qu'il y a d'autre — avec le compte de chacun. Seuls
les types qui ont réellement un écart sont proposés, et la rangée disparaît quand
il n'y en a qu'un : un filtre qui ne filtre rien est une ligne de plus à lire
pour rien.

Rien n'est mis en cache ici : une comparaison sert au moment de déployer, c'est
exactement le moment où une réponse vieille de cinq minutes vaut moins que pas de
réponse.

**Où passe la nuit de calcul.** Un flow dit ce qui dépend de quoi. Il ne dit pas
ce que ça coûte — et sur un projet qui construit pendant quatre heures, c'est
*la* question. DSS a la réponse, éparpillée dans l'historique des jobs : chacun
se décompose en activités, chaque activité écrit un objet et porte une heure de
début et de fin. Personne ne la lit, parce que la lire veut dire ouvrir vingt
jobs et faire l'addition.

`Durées`, dans la barre du haut, la fait. Elle sort sous deux formes :

- **La chaleur.** Chaque carte est peinte par le temps qu'elle a pris, sur un
  dégradé du vert au rouge du thème. Ça tranche une discussion au lieu de
  l'ouvrir : le coin coûteux d'un projet n'est presque jamais là où on le croit.
  L'échelle est en **racine carrée** du rapport au plus lent — en linéaire, un
  projet dont la pire étape fait douze minutes dessine tout le reste au ras du
  bas et donne deux cartes rouges sur un champ vert, ce qui est exact et
  illisible.
- **Le chemin le plus long.** La chaîne de durées la plus longue à travers le
  flow, c'est-à-dire ce qu'un build complet attend réellement. C'est la seule
  partie de la liste qui dit **quoi faire** : une heure gagnée sur ce qui n'est
  pas sur cette chaîne ne change l'heure de fin de rien. Il s'allume sur le flow
  avec le mécanisme du lineage, parce que c'est la même sorte de réponse — un
  parcours dans le projet.

Le panneau donne le total (la somme des dernières durées, soit le travail) et la
longueur du chemin critique (soit l'attente) : **l'écart entre les deux est ce
qui tourne en parallèle**. Chaque objet y porte sa dernière durée, sa moyenne et
le nombre de builds sur lesquels elle est calculée — une moyenne sur trois builds
de ce matin et une sur vingt du mois dernier ne sont pas la même affirmation. Et
la durée de l'objet sélectionné apparaît dans l'inspecteur, parce que la liste
est un top quarante et que la question « et celui-ci ? » se pose de n'importe
lequel.

Les builds **en échec sont écartés** : un job qui s'est arrêté au milieu dit
combien de temps ses étapes ont pris avant de s'arrêter, ce qui n'est pas combien
de temps elles prennent.

**Et en vue macro, ce sont les zones qui répondent.** En dézoomant, les cartes
cessent d'être dessinées — or c'est précisément l'échelle à laquelle on
réorganise un projet, et donc celle où la question devient intéressante : le coin
coûteux d'un projet est presque toujours une *zone*. Chaque boîte se **remplit de
sa part de la nuit** (même dispositif que la part construite pendant un build :
une zone qui mange deux cinquièmes du calcul a l'air remplie aux deux
cinquièmes), son sous-titre devient ce qu'elle coûte, et elle **se borde
d'accent** quand le chemin le plus long la traverse — parce que c'est là qu'il
faut travailler, quoi que coûtent les autres.

Le sous-titre a deux formulations et prend celle qui tient : une boîte large dit
« 11 min 24 s · 11 min 08 s d'attente », une boîte étroite dit « 23 min 44 s ».
Tronquer aurait coupé la seconde moitié, qui est celle qui dit quoi faire.

**La palette, qui est la seule recherche.** Tout ce que cette fenêtre sait
faire est atteignable par un raccourci, et c'est exactement le problème : un
raccourci n'est atteignable que par quelqu'un qui sait déjà qu'il existe. Il y
en a une quinzaine, et le menu contextuel qui aurait pu les lister reste court
exprès.

`Ctrl+K` est donc l'autre porte — une touche, on tape ce qu'on veut, Entrée — et
c'est la porte qui **apprend** les raccourcis plutôt que de les remplacer :
chaque entrée porte le sien.

**La liste des raccourcis est écrite à la main, dans `shortcuts.js`.** Un
raccourci est un fait sur les gestionnaires de clavier, pas sur l'instance : il
n'y a rien à demander au serveur, et la palette ne peut pas tout porter, puisque
certaines touches n'existent que dans un champ de code. Le prix est qu'elle peut
dériver du code — l'ajouter à cette liste fait partie d'ajouter un raccourci.

**AltGr n'est pas un modificateur.** Sous Windows, AltGr arrive comme Ctrl+Alt, et
`[ { ] }` s'écrivent avec lui sur un clavier AZERTY : l'éditeur de code les
prenait pour un accord et ne fermait jamais la paire pour ceux qui en tapent le
plus. `codekeys.js` lit `getModifierState("AltGraph")`. De même, Tab y passe par
`insertText` (l'annulation tient) et Maj+Tab désindente, ce que l'éditeur ne
faisait pas : il indentait aussi.

Il y avait deux champs : celui-ci et un filtre dans la barre du haut, ouvert par
`/`, avec son propre sélecteur `Objets / Colonnes`. Les deux répondaient à la
même question — « où est `sinistres_scores` » — avec des touches différentes,
des résultats différents et un mode colonnes que seul l'un des deux avait. Il
n'y a plus qu'un champ. Ce qui reste dans la barre est un bouton dessiné comme
un champ : c'est là que quelqu'un qui ne connaît pas `Ctrl+K` le trouve, et
`/` y mène aussi, pour la main qui allait chercher l'ancien filtre.

Elle cherche **plusieurs sortes de choses à la fois**, et c'est le but plutôt
qu'une commodité : `sinistres_scores` est un dataset, `montant_prime` une
colonne, `construire` une commande, `RISQUE` un projet et `BUILD_NOCTURNE` un
scénario ; quelqu'un qui ouvre la palette a l'un d'eux en tête et aucune envie de
préciser lequel. Un sigle en tête restreint à une sorte — `>` commandes, `@`
datasets, `!` recipes, `:` colonnes, `#` projets, `*` scénarios, `$` code — pour
quand celle qu'on veut est enterrée sous cent
autres. Les sigles ne s'inventent pas : une rangée de puces sous le champ les
porte, et cliquer une puce écrit le sigle ; `Tab` passe de l'une à l'autre sans
lâcher le clavier.

**C'est cette rangée qui fixe la largeur de la palette**, et pas l'inverse. À
560 px la septième sorte remplissait la ligne exactement ; ajouter les scénarios
mettait les huit libellés en points de suspension d'un coup — « Comma… »,
« Data… », et jusqu'à « T… » pour « Tout ». Une rangée de puces illisible ne
porte plus rien, et c'était toute sa raison d'être.

Le remplacement par un nombre plus grand — 640 px, mesuré en headless — a tenu
sur la machine qui l'avait mesuré et coupé les huit libellés sur une autre. La
largeur d'un libellé dépend de la police qui a vraiment été chargée, et ça,
aucun nombre écrit dans une feuille de style ne le sait. **Donc on mesure**, à
chaque ouverture, dans le navigateur : la rangée est posée en `max-content`, on
lit ce qu'il lui faudrait, on le rend au panneau. Vérifié en forçant une police
nettement plus large : le panneau passe de 640 à 672 px tout seul, et rien n'est
coupé. C'est la seule chose de cette fenêtre que le navigateur calcule au lieu
de peindre, et c'est parce qu'elle n'est calculable nulle part ailleurs.

Deux pièges, chacun payé d'un aller-retour :

- **`getBoundingClientRect` rend le rectangle *transformé*.** Le panneau s'ouvre
  sur une animation qui part de `scale(0.99)`, et la mesure prise là revenait 1 %
  trop petite : six pixels sur six cents, moins d'un pixel par puce, et
  exactement assez pour que six libellés sur huit s'affichent avec des points de
  suspension. C'est `offsetWidth` qu'il faut, qui rend la taille de mise en page.
- **Un pixel de marge par puce**, parce qu'`offsetWidth` arrondit à l'entier et
  que chaque puce peut y perdre une fraction que le rendu, lui, ne perd pas.

Sur une fenêtre trop étroite pour tout montrer, ce sont toujours les libellés qui
cèdent et jamais la ligne : à 620 px, huit puces coupées sur une seule rangée. Les résultats sont groupés par sorte, chaque groupe à la
place que son meilleur résultat lui vaut, pour qu'un titre n'apparaisse qu'une
fois — classés à plat, datasets et recipes s'entrelaçaient et la liste se lisait
« Datasets, Recipes, Datasets ».

**Ce que faisait l'ancien filtre — allumer sur le flow tout ce qui répond —
est un pied de palette, pas une ligne.** Quand la requête répond à plus d'un
objet, le pied dit combien et propose de tous les allumer (`Maj+Entrée`, ou un
clic). Pas une ligne, parce qu'une ligne en tête aurait pris `Entrée` à l'objet
dont on vient de taper le nom, et pas une ligne en queue, parce qu'on ne la
verrait pas sous deux cents résultats. Le filtre allumé reste sur le flow après
la fermeture de la palette, avec sa pastille — « `sinistres` · 11 objets » —,
et `Échap` l'éteint comme un lineage.

Les commandes qui portent sur l'objet sélectionné viennent en tête **et le
nomment** — « Construire cet objet · sinistres_scores » —, parce que la palette
s'ouvre au milieu d'une pensée et qu'une commande sans son objet est une question
plutôt qu'une réponse. Celles qui n'ont pas de sens sur la sélection courante ne
sont pas grisées : elles ne sont pas là.

Le classement est tout ce qui décide si c'est agréable : un préfixe tapé bat un
début de mot, un début de mot bat une faute de frappe, une faute de frappe bat
des lettres éparpillées, et à égalité le libellé le plus court gagne — donc `sc`
trouve `scores` avant `sinistres_collecte`, `sinsitres` trouve `sinistres`, et
`cse` trouve `compute_sinistres_export` sans qu'on ait tapé les tirets bas.

**La tolérance aux fautes est bornée par la longueur.** Une faute à partir de
cinq lettres, deux à partir de dix : à quatre lettres et une faute, `mont`
trouvait tous les `ont` du projet. Elle compte une transposition pour une faute
et non deux, parce que c'est celle qu'une main rapide fait le plus. Et elle ne
s'applique pas au filtre du flow avec le niveau « lettres éparpillées » : dans
une liste classée, `cse` en dixième position ne gêne personne ; sur le flow,
c'est la moitié du projet allumée d'un coup. Ce qui est souligné dans une ligne
est la partie qui a répondu, faute comprise — c'est pour les lignes qui sont là
malgré une faute que c'est le plus utile.

### Les sortes qui coûtent une lecture

Deux sortes ne sont pas dans ce qui est déjà chargé : les colonnes, qui
demandent les schémas du projet, et les scénarios, dont chacun est une lecture
de sa définition.

Les colonnes ont d'abord été lues à la demande — au premier `:`, ou à la
première sélection d'un dataset — avec pour raison que la plupart des visites
ne posent jamais la question. Le raisonnement oubliait l'inspecteur : cliquer
un dataset est le geste le plus courant qui soit, et la liste de colonnes
arrivait *après* le reste du panneau, en le faisant bouger. Et la lecture
n'avait rien de coûteux : les schémas sont dans le listing des datasets, que
le flow lit déjà pour les types et les lignes de l'inspecteur. Le serveur
**garde l'index en répondant le flow**, et la page le demande juste après —
un succès de cache, pas une seconde lecture. Il reste une réponse à part parce
qu'il pèse autant que le flow et que c'est le flow qui doit se dessiner
d'abord. La page le reprend **à chaque flow chargé**, même pour le même projet :
un flow relu après un enregistrement ou une création vient avec un index neuf,
et l'ancien, gardé côté page, lui aurait survécu. « Lecture des schémas… » ne
reste que pour l'instant où il n'a pas atterri, ou un listing qui a échoué.

Les scénarios ont d'abord été lus à la demande eux aussi, au premier `*`, et c'était le mauvais moment : on
tape `*` précisément quand on a un scénario en tête et besoin de lui tout de
suite, et attendre à ce moment-là la lecture de chaque définition du projet est
l'attente la plus mal placée qui soit. Ils sont donc **lus en fond juste après
le flow**, comme les métriques de l'inspecteur et les colonnes : une requête par scénario, dans
le plafond de concurrence du client, pendant qu'on regarde le flow. La réponse
« Lecture des scénarios… » ne reste que pour les quelques secondes où cette
lecture n'a pas atterri. Un flow relu (un build, un enregistrement) ne la
relance pas : rien de ce qui relit le flow ne change un scénario, et relire
cent quarante définitions après chaque enregistrement serait le prix d'une
question que personne n'a posée.
C'est aussi ce qui fait que « Construit par » est dans l'inspecteur dès la
première sélection, et plus seulement après un passage par le panneau.

Trois détails que l'absence de chacun s'est vue :

- **Sans sigle, les scénarios sont quand même cherchés dès qu'ils ont été lus.**
  La palette cherche dans ce qui est chargé — elle le fait déjà des objets du
  flow — et les inclure ne coûte pas une requête.
- **La lecture en vol est partagée.** La palette redemande sa source à chaque
  frappe : sans ce partage, taper six lettres pose six fois une question qui lit
  la définition de chaque scénario du projet.
- **Un échec est retenu et affiché**, pas retenté à chaque lettre — le même
  endpoint répondrait la même erreur autant de fois qu'on tape. Il est oublié au
  prochain flow chargé, parce qu'on repart alors d'une instance qui répond.

Et l'identifiant d'un scénario est dans le sous-titre, pas sur la ligne : DSS
laisse un scénario s'appeler « Build nocturne » et s'identifier `BUILD_NOCTURNE`,
le sous-titre est cherché lui aussi (à un rabais), donc les deux trouvent — et
c'est le nom qu'on lit. L'état y est aussi, ce qui rend `*inactif` cherchable :
c'est la question qu'on se pose avant un déploiement, et elle n'avait pas
d'endroit où être posée.

## Les scénarios

Un scénario est la seule chose de DSS qui écrit dans le flow sans que personne
ne l'ait demandé. D'où deux questions qu'un flow seul ne peut pas poser : qu'est-ce
que ce scénario construit, et — celle que personne ne peut poser aujourd'hui —
**qu'est-ce qu'aucun scénario ne construit**.

Ce qui a été écrit ici n'est pas un gestionnaire de scénarios : DSS en a déjà un,
et en refaire une version donnerait la même chose en moins bien. Ce qui manquait,
c'est de mettre les scénarios **sur le flow**.

La liste pend d'un **bouton** de la barre, pas d'une pastille. Les pastilles y
disent ce qui est allumé *en ce moment* — une comparaison en cours, un lineage,
un build — et s'effacent quand ce n'est plus vrai. Les scénarios d'un projet sont
là en permanence : c'est un bouton, à côté de `Comparer` et `Durées`. Il a pris
la place du sélecteur de projet, que la palette rend inutile ; le nom du projet
ouvert est passé dans le titre de la fenêtre.

### La lecture est à trois valeurs, pas à deux

Répondre à ces deux questions veut dire lire des étapes, et une étape n'est
lisible que parfois. `build_flowitem` nomme les objets qu'elle écrit ; `exec_sql`
et `custom_python` écrivent ce que leur code écrit et ne nomment rien. Alors une
étape **construit des objets nommés**, ou **est comprise et ne construit rien**,
ou **n'est pas comprise du tout** — et seule la troisième rend la couverture d'un
scénario partielle.

Confondre les deux dernières ferait dire à ce client « aucun scénario ne
construit cette table » à propos d'une table qu'un Python écrit toutes les nuits.
C'est la pire des réponses fausses : une réponse assurée. Par la même règle, une
étape de construction qui ne nomme rien de résoluble est une **lacune**, pas une
construction de rien.

### Les orphelins sont une question, pas une preuve

Un objet est orphelin quand **une recipe le produit** — donc quelqu'un a voulu
qu'il se construise — et qu'aucun scénario actif ne le construit. Un objet
qu'aucune recipe ne produit n'est pas orphelin : c'est une source, et le lister
noierait la réponse sous toutes les entrées du projet.

Et la liste porte ce qui pourrait la démentir : les scénarios dont une étape n'a
pas pu être lue sont nommés au-dessus, jamais repliés, parce que l'un d'eux écrit
peut-être un des objets qu'elle appelle orphelins.

**Un scénario inactif ne couvre rien.** Il déclare ce qu'il construirait ; il ne
construit rien. Le compter dirait qu'une table est couverte alors que plus rien
ne l'a écrite depuis le jour où on a éteint le scénario.

### Les déclencheurs : nommer plutôt qu'inventer

C'est le seul endroit de cette fonctionnalité où une réponse inventée serait crue
et suivie d'effet. « Tous les jours à 02:00 » est une phrase que personne ne
revérifie. Donc une période n'est mise en mots que lorsque les champs trouvés en
composent une, et tout le reste revient **nommé avec sa période explicitement non
lue**. Un déclencheur mensuel du démo sort ainsi en « Tous les mois · jour du mois
non lu », et c'est voulu.

Corollaire à l'écriture : un déclencheur dont la forme n'a pas été lue **n'offre
pas d'heure à modifier**. Écrire une heure dans une forme que personne n'a lue est
la façon dont un déclencheur d'un type inconnu se fait discrètement réécrire en
un type connu.

### Un scénario se lit dans l'inspecteur, sur un rail

La définition que DSS rend fait quelques centaines de lignes de JSON dont quatre
cinquièmes sont des champs que personne ne modifie — `creationTag`,
`runConditionStatuses`, `refreshHiveMetastore`.

Deux formes ont été essayées avant celle-ci et jetées. Un panneau à quatre modes
— formulaire d'étapes, texte, JSON brut, comparaison — qui demandait de choisir
une représentation à chaque ouverture : quatre façons de regarder la même chose
n'est pas un gain, c'est une décision de plus. Puis un rendu du scénario **comme
un fichier de paramétrage**, éditable, dont les différences étaient rejouées en
changements nommés : techniquement correct, et invivable — une vue avec perte qui
refuse la moitié des éditions en renvoyant ailleurs est le pire des deux mondes.

Ce qui reste est plus petit et tient **dans l'inspecteur**, à la place du corps
qui décrit un objet du flow. Même aside, même chrome, deux contenus : un scénario
se lit en regardant le flow, pas dans un panneau qui le recouvre. Le corps
« objet » est enveloppé en `display: contents` pour garder exactement la mise en
page qu'il avait quand il était seul — un vrai conteneur aurait avalé le
`margin-top: auto` du lineage, qui est ce qui le colle en bas.

**La liste des étapes est un rail numéroté.** Un scénario est une suite ordonnée :
l'étape 3 ne veut rien dire sans les deux qui la précèdent, et une pile de cartes
ne le dit pas. Le trait vertical est porté par chaque étape *sauf la dernière*, et
pas par la liste : un trait unique tiré sur toute la hauteur dépasse sous la
dernière pastille dès qu'elle est plus haute que les autres — une étape illisible
porte sa raison sur deux lignes — et ce bout de trait qui ne mène nulle part se lit
comme une étape manquante.

**La couleur de la pastille est la lecture à trois valeurs, rendue visible.**
Violet : l'étape construit, et ses objets sont nommés dessous. Neutre : elle est
comprise et n'écrit rien dans le flow. Ambre : ce qu'elle écrit n'a pas pu être
lu, et la raison est en clair sous l'étape plutôt qu'en info-bulle — repliée, elle
se lirait comme « rien à signaler ».

#### Le recensement qui a fixé le périmètre

L'objection qui a fait tout recommencer était « il y a trop de types d'étapes ».
Deux sondes en lecture sur une instance entière — 55 projets, 794 scénarios, 2903
étapes — disent le contraire :

| étapes | part | type |
|---:|---:|---|
| 1954 | 67,3 % | `build_flowitem` |
| 501 | 17,3 % | `run_scenario` |
| 297 | 10,2 % | `custom_python` |
| 79 | 2,7 % | `exec_sql` |
| 38 | 1,3 % | `clear_items` |
| 23 | 0,8 % | `check_dataset` |

Onze types en tout ; trois en couvrent 94,8 %, cinq en couvrent 99,6 %. Le
périmètre est donc : trois types traités à fond, le reste nommé et laissé opaque.

La mesure a aussi corrigé deux noms que ce code avait devinés — `set_project_vars`
et `define_vars`, là où la liste portait `set_project_variables` et
`define_scenario_variables`. Une clé qui ne correspond jamais coûte à l'étape sa
lecture et l'affiche comme illisible pour toujours, en silence. Ces noms ne
s'ajoutent donc plus que depuis ce qu'une instance a réellement renvoyé.

Et le chiffre le plus intéressant des deux sondes : **5 % des scénarios seulement
ont un déclencheur.** Les autres sont des sous-routines qu'un `run_scenario`
appelle — 501 appels, dont un seul scénario qui en déclenche 57. Deux
conséquences directes : « aucun déclencheur » est une information et se dit en
toutes lettres plutôt que comme une liste vide ; et la puce d'un scénario appelé
est en pointillés parce qu'elle ne fait pas ce que les autres font — un scénario
n'est pas un objet du flow, elle ne l'allume pas sur le canvas, elle **l'ouvre**.
C'est le seul endroit où une chaîne se remonte. Et une chaîne se descend autant qu'elle se
remonte : ouvrir un scénario appelé empile celui d'où l'on vient, avec la
position du rail, et un fil `← nom` au-dessus du titre y ramène. Il est hors du
corps qui défile, sur sa propre ligne — un vrai nom ne tient pas à côté du badge
et de la bascule —, et toute autre façon d'ouvrir un scénario (la liste, la
palette, la comparaison) repart d'un fil vide. La bascule `Scénario | Comparer`
est montée dans l'en-tête pour la même raison que sur l'éditeur de recipe : sur un
rail de vingt étapes, elle disparaissait au premier coup de molette.

Le reste de l'en-tête est celui d'un objet du flow — le nom sous le badge, en
entier, coupé par `softBreak()` — et pas la barre d'une ligne de l'éditeur de
recipe. Celle-ci a été essayée : à côté du badge et de la bascule, il restait au
nom 90 px dans un panneau de 386, et même un nom court s'élidait. Un nom
d'identifiant long y perdait sa fin, qui est souvent ce qui le distingue.

#### Le code d'une étape, et ce qui n'est pas encore là

Le chemin d'écriture à changements nommés du serveur est resté entier — `active`,
`step`, `trigger`, `mode`, `objects`, `move`, `remove`, `copy`, `raw` — et
l'édition s'y rebranche une pièce à la fois. La première est **le code** : une
étape SQL ou Python sur huit du recensement, et la seule dont le contenu ne se
lit nulle part ailleurs dans cette fenêtre.

- **Sous l'étape, pas dans l'éditeur de recipe.** Une requête de purge fait trois
  lignes et ne veut rien dire sans les étapes qui l'encadrent ; l'ouvrir dans le
  panneau de recipe l'aurait sortie du rail. L'inspecteur prend la largeur des
  panneaux de code tant qu'un éditeur est ouvert, et la boîte a la hauteur du
  code, entre quatre et vingt-six lignes. Un seul éditeur à la fois : deux
  enregistrements automatiques dans un même panneau, c'est deux pastilles d'état
  à surveiller.
- **Le même contrat que l'éditeur de recipe** : pas de bouton, une pause
  enregistre, la pastille dit où en est la dernière frappe, et fermer — ou ouvrir
  un autre scénario — envoie ce qui n'est pas encore parti.
- **Le texte va où la lecture l'a trouvé.** Le front envoie le texte et le numéro
  de l'étape ; le serveur relit le scénario et demande à la *même* lecture sous
  quelle clé est le code (`sql`, `script`). Une étape de code dont le texte n'est
  sous aucune des clés attendues le dit sous l'étape et refuse l'écriture :
  poser une requête sous une clé que l'instance ne lit pas serait un
  enregistrement qui a l'air de marcher et ne change rien. La sonde des scénarios
  imprime désormais les champs texte de chaque étape de code, pour que cette liste
  ne grandisse que depuis une vraie instance.
- **Ce qui a changé dans DSS entre-temps n'est pas écrasé.** Chaque envoi porte
  le texte qu'il remplace ; s'il n'est plus celui que DSS tient, le serveur
  répond 409 et l'éditeur le dit. Pour une recipe on s'en passe, mais un
  scénario se partage davantage, et un enregistrement automatique écraserait la
  modification d'un collègue sur une frappe, sans qu'aucun des deux le voie.

**Un scénario écrit en Python n'a pas d'étapes, il a un script**, et où DSS le
range n'a encore été lu sur aucune vraie instance. Trois places sont plausibles :
dans les réglages sous `params.customScript.script`, ou derrière l'endpoint
`payload` — qui peut répondre le texte nu ou `{"script": …}`, la forme que lit et
écrit le client Python de Dataiku, avec `extension=py`. La lecture les essaie dans
cet ordre et **note où elle l'a trouvé** ; l'enregistrement écrit à cet endroit et
dans cette forme, jamais ailleurs. Une réponse qui n'est aucune des trois est dite
sous « Script » avec ce que l'instance a répondu, plutôt que d'ouvrir un éditeur
vide dont l'enregistrement effacerait le vrai script. Le démo sert les deux
places — `ALERTE_DERIVE` derrière l'endpoint, `RECALCUL_RATIOS` dans ses
réglages — et refuse un texte nu en écriture, pour qu'un client qui renverrait une
autre forme que celle qu'il a lue échoue là aussi. Et un script rangé dans les
réglages n'est comparé qu'une fois, comme un script ligne à ligne, et pas une
seconde fois comme un réglage d'une seule longue chaîne.

Le reste — mode, objets, ordre, activation — attend encore son interface ; le
contrat, lui, est déjà le bon.

### La carte : qui lance quoi

Dix-neuf scénarios sur vingt n'ont pas de déclencheur. « Quand ce scénario
tourne-t-il ? » ne se lit donc presque jamais dans le scénario lui-même : la
réponse est un autre scénario qui le lance, ou un dataset dont le changement le
déclenche — et le scénario qui construit ce dataset. La carte lit cette chaîne, et
seulement ce qui est déclaré :

- **une étape `run_scenario`** : A lance B ;
- **un déclencheur sur dataset** : B surveille X, et A nomme X parmi ce qu'il
  construit. C'est tracé A → X → B plutôt que A → B, parce que X *est* la raison,
  et qu'une raison qu'on ne voit pas se lit comme un appel.

Ce que cette lecture ne voit pas est dit sous la carte et jamais comblé : une étape
en code peut lancer n'importe quel scénario sans le déclarer — ces scénarios
portent un `≈` —, et une construction récursive peut reconstruire en amont un
dataset qu'un déclencheur surveille sans l'avoir nommé. Relier ces cas-là
reviendrait à deviner ce que DSS reconstruira une nuit donnée. Un lien déclaré
mais éteint — étape désactivée, déclencheur coupé, scénario inactif — est tracé en
pointillés : il ne part pas, mais il repartira si on le rallume. Un scénario lancé
par une étape et absent du projet a sa propre boîte, en ambre, plutôt que de
disparaître du dessin.

**Le calcul est en Go, comme le flow.** La carte sort de la même mise en page par
couches que le flow, avec des coordonnées finales, et les ensembles amont / aval
de chaque boîte y sont déjà calculés : le navigateur ne fait que tracer et
allumer. Elle est dessinée en SVG et pas sur le canvas, parce qu'elle a quelques
dizaines de boîtes et pas des milliers, et qu'elle vit à côté du flow au lieu de
le remplacer — le graphe n'a qu'un premier plan, et c'est le flow. Les scénarios
sans aucun lien sont nommés et pas dessinés : une colonne de cent boîtes isolées
ne dit rien qu'un compte ne dise.

**Elle vient avec la liste.** La lecture du projet — une requête par scénario —
était déjà faite pour la liste et la palette ; la carte et les dépendances de
l'inspecteur en sont une autre vue, sans une requête de plus. Le panneau s'élargit
en mode carte et se fixe à gauche de la fenêtre, pour laisser l'inspecteur à
droite : un clic sur une boîte ouvre son scénario, et cliquer dans l'inspecteur ne
ferme pas la carte, puisque c'est la suite du même geste.

### Créer, c'est copier

La même règle que pour les datasets, et pour une raison plus forte encore : la
forme d'un scénario bouge d'une version de DSS à l'autre bien plus que celle d'un
dataset. Un scénario neuf est donc la **copie** d'un scénario qui marche déjà sur
l'instance visée, avec l'identité et l'historique retirés. Il n'y a pas de modèle
littéral de dernier recours comme pour les datasets : quand il n'y a rien à
copier, on refuse et on le dit.

Et la copie arrive **inactive**, quel que soit l'original. Créer quelque chose qui
se met à écrire dans le flow sur un horaire que personne n'a encore lu n'est pas
un défaut qu'on devrait avoir à défaire.

### Comparer

La différence qui compte le plus avant un déploiement n'est pas dans le flow. Un
scénario actif sur design et éteint sur automation laisse deux flows qui se
lisent à l'identique et une instance qui a cessé de se construire. Les scénarios
sont donc des objets de la comparaison, avec leur propre clé — un scénario et un
dataset peuvent porter le même nom sans être la même chose — et ce qui est comparé
est ce sur quoi on agit : l'état actif d'abord et dans ces mots, les déclencheurs
en phrases, les étapes ligne à ligne.

**Des mots ne suffisent pas à dire qu'une étape a changé.** Deux purges SQL se
lisent toutes deux « Exécute du SQL » ; celle de prod garde trente jours et celle
de design quatre-vingt-dix. La comparaison en phrases les disait identiques. Le
scénario comparé seul — `Scénario | Comparer` dans l'inspecteur, ou un clic sur
sa ligne dans la liste des écarts — compare donc **les réglages bruts**, champ
par champ, et plus leur lecture :

- **Les étapes et les déclencheurs sont alignés**, par type et par nom, comme deux
  listes ordonnées (plus longue sous-suite commune). Comparées par position, une
  étape insérée en troisième rendrait « modifiées » toutes celles qui suivent.
  L'identifiant n'entre pas dans la clé : un scénario refait à la main sur l'autre
  instance ne le partage pas, et l'écart se lit alors comme un champ `id`.
- **Chaque paire est comparée feuille à feuille**, sous le chemin du JSON
  (`params.sql`, `params.builds[0].itemId`). C'est le seul nom qui ne soit pas une
  invention, et un champ que ce client ne connaît pas diffère quand même.
  Un texte de plusieurs lignes — une requête, un script — arrive déjà comparé
  ligne à ligne, avec la gouttière à deux colonnes du diff de recipe.
- **Ce qui est laissé de côté est nommé** : `versionTag`, `lastRun` et leurs
  voisins sont l'historique que chaque instance tient de *sa* copie, différents
  par construction. Les taire ferait dire « identiques » à plus que ce qui a été
  regardé ; ils sont donc écrits en bas, comme non comparés.
- **Un script illisible d'un côté n'est jamais « identique ».**
- **Une étape modifiée se replie**, et une repliée garde son compte de champs sur
  sa ligne : repliée, elle dit encore combien elle cache. Le repli se fait sur le
  DOM déjà là plutôt qu'en redessinant — redessiner remettait le panneau en haut
  d'une longue liste, loin de l'étape qu'on venait de replier — et il est retenu
  à côté de la comparaison, pour qu'un aller-retour `Scénario | Comparer` ne
  déplie pas ce qu'on avait replié.

**L'utilisateur d'exécution peut être écarté, et seulement lui.** Sur une vraie
paire design / automation, la plupart des scénarios différaient par `runAsUser` :
l'automation fait tout tourner sous un compte de service, par politique et pas
par dérive, et ce champ-là noyait les écarts qui comptent. Un réglage le retire
donc de la comparaison — pas une liste libre de champs à ignorer, qui finirait
par cacher la purge à trente jours qu'on cherchait. Deux orthographes exactes
(`runAs`, `runAsUser…`) et pas un préfixe : `runAsync`, que porte une étape
`run_scenario`, commence par les mêmes lettres et n'a rien à voir. Et ce qui est
écarté reste dit, séparé de l'historique parce que la raison n'est pas la même :
l'historique diffère par construction, ce champ diffère pour de vrai et quelqu'un
a choisi de ne pas le regarder. La liste des écarts du projet porte la même
phrase — une liste raccourcie par une préférence qui ne le dirait pas se lirait
comme deux instances d'accord.

La liste des écarts du projet profite de la même lecture : la définition lue pour
l'instantané est gardée, et ce que les phrases ne voient pas y devient une raison
(« étape 4 « Purge » : params.sql diffère », « script différent : +1 ici, −1
là-bas »). Le détail reste à un clic, dans le panneau qui a la place de le
montrer — l'inspecteur prend alors la largeur des panneaux de code, poignée
comprise, parce qu'une comparaison de scénario porte du code et qu'un rail
d'étapes, non.

### Ce que la sonde décidera

La liste des scénarios est dans la référence REST publiée ; les étapes et les
déclencheurs n'y sont pas. Les formes mises en mots ici sont celles que le démo
sert, et rien de plus n'est prétendu :

```sh
PROBE_PROJECT=MON_PROJET go test ./internal/dss -run ZZProbeScenarios -v
```

Elle imprime le listing, un scénario entier, sa charge utile et ses dernières
exécutions, sans rien écrire. Ce qu'elle dira fera grandir la liste des périodes
qu'on accepte de traduire — et rien d'autre ne devrait la faire grandir.

## L'historique d'un objet

DSS commite chaque sauvegarde d'un projet dans un dépôt Git qui lui est propre :
un fichier par objet — `recipes/compute_x.json` pour les réglages,
`recipes/compute_x.py` pour le code, `datasets/t.json` — et un message qu'il
écrit lui-même (« Saved recipe: P.compute_x »). L'API l'expose sous
`/git/actions/` : un log filtrable par chemin, et le patch de n'importe quel
commit ou entre deux commits. C'est la réponse à « qu'est-ce qui a changé dans
cette recipe ? » sur une même instance — ce que la comparaison entre instances
ne pouvait pas donner, et ce que la chronologie ne fait que nommer.

### Ce qui est lu

Les commits d'un objet sont ceux de ses fichiers, lus un chemin à la fois et
fusionnés. L'extension du code suit le langage (`.py` et `.sql` — requête comme
script — vus sur une vraie instance, `.R`, `.sh`… par analogie) ; un type de recipe dont
l'extension n'est pas connue est suivi par ses seuls réglages, et c'est écrit
au-dessus de la liste plutôt que de deviner une extension.

**Un renommage coupe le log filtré par chemin** : avant lui, le fichier avait un
autre nom. Le message de DSS le dit — « Renamed dataset P.ancien to P.nouveau »
pour un dataset, « Renamed recipe ancien to nouveau » *sans* le projet pour une
recipe, les deux vus sur la même instance — donc l'ancien nom est suivi aussi,
sur cinq renommages au plus, code compris pour une recipe. Sur une vraie
instance, un dataset renommé deux fois retrouvait ainsi six sauvegardes au lieu
d'une. Les anciens chemins voyagent avec la liste, pour que le diff d'une
sauvegarde antérieure au renommage soit filtré sur le bon fichier.

**Il n'y a pas d'appel « fichier à telle version ».** Une version n'est donc
jamais montrée entière : ce qui est montré est un patch — ce qu'une sauvegarde
a changé, ou tout ce qui a changé depuis — relu en Go dans les lignes que la
comparaison entre instances dessine déjà, avec un numéro de chaque côté (le plus
récent d'abord). Les lignes entre deux morceaux sont repliées en disant combien.
Un intervalle qui a touché d'autres objets le dit en bas : « 10 autres fichiers
du projet ont changé dans cet intervalle ».

### Les bundles sont dans le même historique

Un bundle est un tag sur le commit dont il a été construit
(`dss-bundle-PROJET-id`). Le dernier est cherché dans le log du **projet**, pas
de l'objet — un bundle est posé sur le dernier commit du moment, rarement sur
une sauvegarde de cet objet-là — et la vue s'ouvre sur ce qui a changé depuis
quand il y en a : c'est ce qui partira au prochain déploiement, sans passer par
une autre instance. Quand aucun bundle n'est trouvé dans les deux cents derniers
commits, c'est écrit.

Dans la liste, un bundle est donc un **séparateur entre deux sauvegardes**, pas
une pastille sur l'une d'elles. La première version collait le tag sur le commit
qui le portait, et il n'apparaissait que là où ce commit était justement une
sauvegarde de l'objet : presque toujours sur un scénario, parce qu'un commit
manuel juste avant la livraison embarque le scénario retouché, presque jamais
sur un dataset, dont chaque sauvegarde est son propre commit automatique. Le
serveur compte, pour chaque bundle, les sauvegardes de l'objet qui le suivent,
et le séparateur se pose à cet endroit. « Qui le suivent » se lit dans l'ordre
du log, pas dans les dates : deux commits de la même seconde enjamberaient un
bundle au hasard. Plusieurs bundles entre les deux mêmes sauvegardes portent la
même version de l'objet et ne font qu'une ligne, le plus récent nommé.

Le projet peut avoir des modifications pas encore commitées ; `/git/status` le
dit, et la vue aussi, puisque le dernier commit n'est alors pas tout à fait ce
qui est à l'écran.

### Lu en fond, gardé par commit

Le journal du projet ne nomme aucun fichier : un objet ne se retrouve qu'en
demandant le log filtré sur chacun des siens, deux requêtes par recipe, plus à
travers les renommages. Ouvrir l'onglet coûtait ainsi 0,6 à 1 s sur l'instance
mesurée. Cette lecture est donc faite en fond, pour chaque recipe, dataset et
scénario, dès que le flow est lu, sur la voie basse priorité comme les
métriques de l'inspecteur.

Le cache n'a **pas de durée de vie** : il est rattaché au commit auquel il a
été lu. À chaque ouverture, une requête courte demande le dernier commit ; si
c'est le même, le cache répond (≈ 90 ms mesurés, contre 0,6 à 1 s). Sinon, le
diff entre les deux commits nomme les fichiers touchés, et seuls les objets qui
y vivent sont relus — une sauvegarde faite dans la fenêtre de DSS coûte un
objet, pas le projet. Un diff illisible vide tout le cache plutôt que d'en
garantir une partie au hasard. Une durée de vie aurait été plus simple et
fausse : une sauvegarde de la minute serait restée invisible jusqu'à
l'expiration. Seul `/git/status` est relu à chaque fois, puisque des
modifications non commitées ne changent pas le dernier commit.

**Gardé aussi d'une session à l'autre.** Puisque rien n'y dépend de l'heure,
le cache survit au redémarrage sans rien deviner : il est écrit sur disque
(`<cache utilisateur>/dku/history/<instance>/<projet>.json.gz`) à la fin de
chaque lecture de fond qui l'a fait bouger, et relu à la première question de
la session — qui compare son commit au dernier, exactement comme en mémoire.
Mesuré sur le démo à l'échelle 40 et 100 ms par requête : la lecture complète
coûte 1 965 objets et une minute de la voie de fond, payée à chaque lancement ;
un lancement au même commit n'en relit aucun. Trois précautions :

- **L'URL de l'instance est dans le fichier.** Un nom d'instance est une
  étiquette de la configuration et peut être pointé ailleurs ; un cache lu sur
  un autre DSS garantirait des commits que celui-ci n'a jamais eus.
- **Seuls les objets sont gardés.** Le journal du projet (où sont les bundles)
  et qui est qui sont relus à chaque session. Un bundle est un tag, et poser un
  tag ne bouge aucun commit : les séparateurs sont donc placés à chaque requête,
  depuis le journal relu, jamais depuis ce qui a été gardé.
- **Le démo ne garde rien par défaut** (`-history <dir>` pour l'activer) : un
  démo qui se souviendrait de sa dernière exécution cacherait la première
  lecture, qui est celle qui vaut d'être regardée.

**Les métriques passent avant.** Les deux lectures de fond partageaient la voie
basse priorité, et côte à côte chacune prenait deux fois plus longtemps : les
métriques de l'inspecteur 38 s au lieu de 19 sur le démo. L'historique attend
maintenant qu'elles aient fini avant de lire les objets qui lui manquent — les
métriques sont ce que montre chaque clic, l'historique ce que montre un onglet,
qui lit son objet à la demande en attendant.

### Les scénarios aussi

Un scénario est un fichier du même dépôt, `scenarios/ID.json` (« Saved scenario
P.ID (id: ID) »), qui porte ses déclencheurs, ses étapes et le code de ses
étapes Python. Lu sur une vraie instance, son historique est fait surtout de
`runConditionType` qui passent de `DISABLED` à `RUN_IF_STATUS_MATCH` : c'est ce
qu'on y cherche, et le patch du JSON le montre tel quel plutôt que de le
retraduire dans le rail. Le script d'un scénario tout en Python est suivi sous
`scenarios/ID.py` par analogie avec les recipes — pas encore vu sur une
instance. Un scénario ne se renomme pas : son identifiant est fixe, seul son
nom d'affichage change, et c'est une sauvegarde comme une autre.

L'historique loge dans l'inspecteur, troisième position de `Scénario |
Comparer | Historique` — toujours offerte, alors que `Comparer` n'apparaît que
s'il existe une autre instance. Il prend la largeur du code, comme la
comparaison.

## Ce qui a changé

Ouvrir un projet partagé, c'est d'abord se demander ce qui a bougé depuis la
dernière fois. DSS le sait — chaque projet tient une chronologie, une ligne par
action — mais la rend dans l'ordre où elle s'est écrite : il faut la remonter à
la main et reconstituer, objet par objet, ce qui compte.

### Regrouper par objet, en Go

`internal/dss/timeline.go` lit la chronologie et la retourne : un objet par
ligne, avec sa dernière action, tous ceux qui l'ont touché, et un verdict.
**Créé** si l'objet est né dans la période, même modifié ensuite ; **supprimé**
si la dernière action est une suppression ; **modifié** sinon. Une action que
ce lecteur ne connaît pas garde le mot de DSS, en minuscules, plutôt que d'être
rangée sous un mot qu'il connaît.

Le serveur place ensuite chaque objet sur le flow, sur l'identifiant **et** la
sorte : une recipe et un dataset peuvent porter le même nom, et allumer la
mauvaise carte est pire que n'en allumer aucune. Ce qui n'a pas de carte — un
scénario, le projet lui-même, ce qui a été supprimé — reste dans la liste, et le
dit. Un scénario de la liste s'ouvre dans l'inspecteur.

### Une chronologie se lit par nombre, pas par date

L'endpoint rend les N dernières actions, pas celles d'une période. Mille actions
couvrent une semaine d'un projet calme et une journée d'un projet agité. Quand la
lecture revient pleine et que sa plus vieille action est plus récente que le
début de la période, la période n'est pas couverte, et c'est écrit sous les
contrôles, jamais replié : « rien n'a changé avant mardi » et « l'historique lu
s'arrête à mardi » se ressemblent dans une liste, et un seul des deux est vrai.
Une action qui ne nomme aucun objet — une forme que ce lecteur ne connaît pas —
est comptée, pas jetée en silence.

### Une chronologie verticale, en séances

La liste a d'abord été celle de la comparaison : un objet par ligne, avec qui et
quand. Elle répondait à « quoi », mal à « qui a fait quoi, et quand » — un objet
touché par trois personnes en une semaine ne disait ni l'ordre, ni le moment.
La liste est devenue une chronologie, et la question était **horizontale ou
verticale**. Verticale, parce que le panneau est étroit et que les noms sont
longs : un axe horizontal aurait coupé `NUMERO_DOSSIER_ETABLISSEMENT_REFERENT` ou
fait défiler de côté. L'axe horizontal reste, en petit, pour ce qu'il fait
bien : la forme de la période d'un coup d'œil, une barre par heure (24 h) ou
par jour, cliquable pour amener la liste à ce moment-là.

L'unité n'est pas l'action mais la **séance** : les actions d'une même personne
sans pause de plus de 45 minutes. La chronologie brute dit neuf fois de suite
« compute_x modifié » ; ce qui s'est passé, c'est qu'une personne a passé
l'après-midi dessus, et touché au passage le dataset qu'elle écrit. Le
découpage se fait en Go (`bySession`), comme les jours (« Aujourd'hui »,
« Hier », « Lundi 28 septembre ») et les barres, sur l'horloge locale : un jour
est celui de l'utilisateur, pas celui d'UTC. Deux personnes qui travaillent en
même temps donnent deux séances qui se chevauchent, rangées par leur fin.

Une séance d'un gros projet peut toucher cinquante objets ; elle en montre cinq
et dit combien d'autres. Un objet créé dans une séance et supprimé dans une
suivante le dit (« supprimé depuis ») plutôt que « pas sur le flow », qui serait
vrai mais ne dirait pas pourquoi.

Les jours que l'historique lu n'atteint pas sont **hachurés** dans les barres,
pas vides : un jour non lu n'est pas un jour calme.

### Qui : une pastille par personne

`/auth/info` dit à qui appartient la clé d'API ; une clé personnelle est son
propriétaire. Chaque personne active dans la période a sa pastille, avec son
nombre d'actions, et un clic l'éteint ou la rallume. Le filtre a d'abord été un
seul bouton, « Sans les miens » ; c'est maintenant un cas particulier — éteindre
sa propre pastille, marquée « Vous » — et on peut aussi bien ne regarder que le
travail d'une collègue.

Le filtre s'applique **aux actions**, avant tout regroupement, côté serveur
(`hide=`). Un objet modifié par moi et par quelqu'un d'autre reste, mais ne
montre plus que ce que l'autre a fait, et sa couleur sur le flow suit : c'est
l'autre modification qui est la nouvelle. Une personne éteinte reste dans les
pastilles, pour pouvoir la rallumer. Une instance qui ne dit pas à qui est la
clé ne marque personne comme « Vous », et le dit.

### Un canal du flow, pas un nouveau

Les changements peignent les cartes par le même canal que la comparaison entre
instances (`setDiff`) : ce sont deux énoncés du même genre sur une carte, et un
seul possède le flow à la fois. Lancer l'un éteint l'autre, et les durées. Le
vert de « créé » est celui de « seulement ici » : dans les deux cas, c'est ce qui
est nouveau.

## Voir les lignes

Deux questions qu'on quittait l'outil pour poser : *à quoi ressemblent ces
données ?* et *qu'est-ce que ma requête rend ?* La seconde surtout — sans
réponse, la boucle était « enregistrer, construire, attendre, ouvrir le dataset
dans DSS », pour découvrir une jointure qui multiplie les lignes.

### Deux flux, lus puis raccrochés

DSS rend les lignes en flux TSV, pas en JSON, et un flux se lit **en entier si le
lecteur ne raccroche pas** : un dataset d'un milliard de lignes est envoyé tant
qu'on écoute. `internal/dss/data.go` lit donc cent lignes, plus une — la seule
façon de savoir qu'il y en a d'autres sans les lire toutes — puis ferme la
connexion. « 100 lignes, et d'autres après » et « 100 lignes » sont deux
réponses différentes, et la seconde n'est donnée que si le flux s'est vraiment
terminé.

Le format est le `tsv-excel` de DSS : tabulations, et guillemets à la manière
d'Excel quand une valeur contient une tabulation, un saut de ligne ou un
guillemet. `encoding/csv` le lit tel quel.

Trois choses sont dites avec les lignes, parce qu'elles changent leur lecture :

- ce sont **les premières** dans l'ordre où DSS lit, pas un échantillon ;
- une cellule vide peut être une chaîne vide ou un `NULL` : l'export ne les
  distingue pas, et l'aperçu ne va pas inventer la différence ;
- une valeur de plus de 400 caractères est coupée — une colonne de texte libre
  d'une vraie instance tient parfois un document par ligne.

Les colonnes numériques sont alignées à droite d'après le type **déclaré** dans
le schéma, décidé en Go. L'aperçu ne part qu'à la demande : rien n'est lu
d'avance, puisque chaque lecture fait travailler la base.

### Filtrer et trier le dataset, profiler les lignes lues

Deux opérations qui se ressemblent à l'écran et qui ne portent pas sur la même
chose, et c'est cette différence qui a décidé où chacune se fait.

**Le filtre porte sur le dataset.** Cent lignes d'une table d'un million ne
disent rien de la ligne qu'on cherche ; masquer celles qui ne passent pas
parmi les cent lues donnerait « 3 lignes » là où il y en a dix mille. Le filtre
part donc chez DSS, dans le paramètre `filter` de `/datasets/{nom}/data/`, et
les lignes rendues sont les premières **qui le passent**, trouvées sur tout le
dataset. Le coût est dit avec : pour trouver cent lignes rares, DSS a pu en lire
beaucoup plus.

La page n'écrit jamais de formule. Elle envoie des termes — colonne, opérateur,
valeur — et `internal/dss/rowfilter.go` les écrit dans le langage de formules
de DSS (`strval`, `numval`, `contains`, `isBlank`), décide quels opérateurs une
colonne offre d'après son type déclaré (un nombre se compare comme un nombre,
`9 < 10` ; une chaîne n'a pas d'ordre dans les formules, donc pas de `>`), et
refuse avant d'envoyer ce qui ne colle pas au schéma : une colonne absente, un
« beaucoup » dans une comparaison numérique. « Contient » ignore la casse, comme
un champ de recherche. La formule envoyée est affichée sous les filtres : c'est
elle qu'il faut lire quand les lignes ne sont pas celles attendues.

**Ne pas croire DSS sur parole.** Le paramètre `filter` est documenté, mais une
instance qui l'ignorerait rendrait les lignes non filtrées sous un en-tête
« filtrées » — exactement l'erreur qui sera crue. Les lignes revenues sont donc
**revérifiées en Go** contre les mêmes termes, avant que les valeurs longues ne
soient coupées. Une seule qui ne passe pas, et le panneau dit, au-dessus des
lignes et pas dans les notes, que DSS n'a pas appliqué le filtre et que ce sont
les premières lignes du dataset. La vérification penche vers l'acceptation là
où le comportement des formules n'est pas certain (ce que `numval` fait d'une
cellule vide, si une cellule d'espaces est vide) : une fausse alerte serait
crue aussi. `dku-demo -filters=false` sert une instance qui ignore le paramètre,
et `PROBE_FILTER=colonne=valeur` pose la question à une vraie.

**Le tri des lignes lues** est ce qui reste quand la base ne peut pas être
interrogée (voir plus bas) : l'endpoint de données de DSS ne trie pas, et trier
sur place est juste à condition de ne pas présenter le résultat comme les cent
plus grandes valeurs — le menu dit « Trier les lignes lues ». Les deux ordres
de chaque colonne sont calculés en Go avec les lignes — parce que c'est en
triant qu'un tableau ment discrètement : `"10"` avant `"9"`, une cellule vide en
tête d'un tri décroissant, un `n/a` au milieu des nombres. Ici les nombres se
trient comme des nombres, ce qui n'en est pas vient après, et les vides
toujours en dernier ; le numéro de ligne reste celui de la lecture. La page ne
fait que réordonner par indices.

Le profil sous chaque nom de colonne — histogramme pour un nombre, part des
trois valeurs les plus fréquentes sinon, vides, « toutes différentes » — est
compté en Go sur les mêmes lignes, avant que les valeurs longues ne soient
coupées, et l'infobulle commence par « Sur N lignes lues, pas sur le dataset ».
Une valeur trop longue pour être affichée entière n'est jamais proposée comme
valeur fréquente, et une cellule coupée ne propose pas `=` mais « commence
par » son début affiché : filtrer sur ce qu'on voit serait filtrer sur une autre
valeur.

Tout passe par le menu contextuel de l'application, qui reste court : trois
valeurs fréquentes au plus, puis « Autre filtre sur cette colonne… » qui ouvre le
formulaire. Le résultat d'une requête de recipe a le même tableau, le tri et le
profil, mais pas le filtre — il se relit en l'exécutant.

### Interroger la table plutôt que DSS

L'endpoint de données fait passer le dataset **à travers DSS** : un filtre y est
évalué au fil du flux, si bien qu'une valeur rare fait traverser toute la table
avant que cent lignes soient trouvées, et rien ne peut être trié ni compté sans
tout lire. Quand le dataset est une table d'une base que ce client sait écrire,
la même question est posée **à la base**, par l'API de requêtes de DSS
(`/sql/queries/`, celle qu'utilise déjà `Exécuter`) sur la **connexion du
dataset** : la base élague, trie et compte, et ce sont toujours les droits DSS
sur la connexion qui s'appliquent.

Une connexion directe à Snowflake avec un jeton personnel a d'abord été écartée
— un second secret à garder, des droits qui ne sont plus ceux de DSS, une seule
base couverte — puis ajoutée, en option, parce que l'API de requêtes de DSS
coûte un aller-retour de plus et passe par les droits du compte de service de
la connexion, quand on veut souvent lire avec les siens. Voir « Snowflake
direct » plus bas.

`internal/dss/tablesql.go` écrit le SQL à partir des mêmes termes que la
formule, dans **six dialectes seulement** — Snowflake, PostgreSQL, Redshift,
Greenplum, Oracle, SQL Server — dont il connaît les guillemets (`"…"` partout),
la limite (`LIMIT`, `TOP`, `ROWNUM`), l'ordre aléatoire et la façon de mettre
les vides en dernier (un `CASE`, que SQL Server accepte quand `NULLS LAST` lui
manque). Hors de ces six, et dans tous les cas où le SQL serait une
supposition, il refuse et la lecture passe par DSS, en disant pourquoi :

- un dataset défini par une requête, ou une table dont le nom utilise une
  variable sans valeur ;
- un terme sur une colonne `date` ou `boolean` : la comparaison à une chaîne ne
  se lit pas pareil d'une base à l'autre ;
- une valeur avec une barre oblique inverse : Snowflake et Redshift la lisent
  comme un échappement, PostgreSQL non ;
- `LIKE` échappe avec `!`, qu'aucun des six ne traite à part dans une chaîne ;
- sous Oracle, `''` *est* `NULL` : « est vide » y devient `IS NULL` seul, et
  « n'est pas vide » `IS NOT NULL` seul — l'autre moitié serait toujours
  fausse.

Ne passent par la base que les lectures qui y gagnent — filtre, recherche,
tri, tirage. Les premières lignes simples restent sur l'endpoint de DSS, qui
marche partout. Une base qui refuse — droit manquant, erreur SQL — renvoie la
lecture à DSS, et le panneau le dit **au-dessus des lignes** ; un refus de droit
est retenu pour la connexion jusqu'au prochain changement de réglages, sans
quoi chaque lecture filtrée paierait un aller-retour perdu avant de retomber.
La recherche ne porte que sur les colonnes `string`, des deux côtés : mettre un
nombre en minuscules ne s'écrit pas pareil partout, et les deux chemins doivent
trouver les mêmes lignes.

Ce que la base rend est revérifié contre les termes, comme ce que DSS rend.
`PROBE_TABLE=1` affiche le plan d'une vraie table, `PROBE_RUN=1` le lance.

**Un dataset sans schéma se lit dans sa table.** Un dataset pointé sur une table
existante et jamais construit n'a pas de schéma dans DSS : personne ne l'a
calculé. L'endpoint de données lit à travers ce schéma, et rendait un tableau
vide — sans erreur, ce qui est pire. Quand la définition ne déclare aucune
colonne et que la table s'interroge, la table est **interrogée pour ses
colonnes** (une requête d'une ligne, son schéma à elle), qui servent ensuite de
schéma au plan : la lecture, le filtre, le tri et le comptage passent par la
base, et une note dit en tête d'où viennent les colonnes. Quand elle ne
s'interroge pas, la lecture tente DSS et, s'il refuse, l'erreur dit qu'il
n'y a pas de schéma et comment en obtenir un — jamais un tableau vide sans
explication.

### Snowflake direct

Les réglages peuvent nommer des connexions DSS Snowflake à lire **directement
dans Snowflake**, avec un jeton d'accès programmatique (PAT) : l'aperçu d'un
dataset, ses filtres, tris et comptages, les colonnes d'une table au schéma
jamais calculé, et l'exécution d'une recipe. Trois choix :

- **L'API SQL de Snowflake, pas un pilote.** `POST /api/v2/statements` est du
  HTTPS et du JSON : `internal/snowflake` est `net/http` et rien d'autre, sans
  dépendance ajoutée au dépôt. Une requête qui dépasse la réponse revient en
  202 avec un identifiant, interrogé jusqu'à ce qu'elle finisse. Les dates
  arrivent en nombre de jours et les horodatages en secondes depuis l'époque ;
  elles sont réécrites comme DSS les écrit, et les types nommés comme DSS les
  nomme, pour que la même table se lise pareil par les deux chemins.
- **Un seul aiguillage.** Toutes les lectures qui passaient par l'API de
  requêtes de DSS passent par `queryRows` ; c'est là, et seulement là, que la
  requête part vers Snowflake quand sa connexion est nommée (`SetDirect`).
  Aucune fonctionnalité ne sait par quel chemin elle lit — et le panneau le
  dit : « lu par Snowflake direct, à la place de snowflake_prod dans DSS ».
  Pour une connexion lue directement, même les premières lignes passent par
  la base, puisque c'est ce qu'on a demandé.
- **Les noms entre guillemets se résolvent sans casse.** DSS écrit les noms de
  table entre guillemets, et une connexion « non sensible à la casse » les lit
  comme Snowflake lit ceux qui n'en ont pas. Envoyés tels quels,
  `"dev_DB_SPIDER"` cherchait exactement cette casse et la base, qui est
  `DEV_DB_SPIDER`, « n'existait pas ». Chaque requête part donc avec
  `QUOTED_IDENTIFIERS_IGNORE_CASE` : un nom présent sous deux casses échoue en
  disant l'ambiguïté, il n'en choisit pas une. L'API SQL refuse ce paramètre
  dans la charge utile (erreur 391917) : il part en première instruction de la
  même requête (`ALTER SESSION …;`, `MULTI_STATEMENT_COUNT` à 0), qui partage
  sa session avec la requête, et les lignes se lisent sur le dernier des
  identifiants rendus.
- **Une lecture par DSS dit pourquoi, même sans filtre.** Quand la lecture
  directe est configurée mais qu'un dataset est quand même lu par DSS (table
  absente de la définition, variable sans valeur, connexion non listée dans les
  réglages, refus), la note du panneau en donne la raison (`source.why`). Avant,
  seul un filtre ou un tri demandé déclenchait un bandeau : une connexion
  oubliée dans les réglages se lisait « lu par DSS » sans explication.
- **Pas de repli silencieux.** Un jeton absent ou refusé est une erreur dite,
  pas une lecture rendue discrètement à DSS : on a demandé à lire avec ses
  propres droits, et un repli lirait avec d'autres. Les variables DSS sont
  remplacées avant l'envoi exactement comme pour DSS (voir « Les variables ») ;
  une variable sans valeur arrête la requête au lieu de partir telle quelle.

La base et le schéma par défaut du profil jouent le rôle de ceux de la
connexion DSS, pour une recipe qui nomme ses tables sans les qualifier. Le
jeton vit dans le trousseau, ou dans `DKU_SNOWFLAKE_TOKEN`. `Tester` demande à
Snowflake qui il voit, avec quel rôle et quel entrepôt. Le démo le montre avec
`-snowflake`, sur une API SQL synthétique qui répond aux mêmes requêtes que son
API de requêtes DSS.

### Compter, tirer, choisir les colonnes

**Compter** n'existe que dans la base (`COUNT(*)` avec le filtre). Compter par
l'endpoint de DSS voudrait dire tout lire ; et le nombre de lignes que DSS
affiche est une métrique calculée à un moment passé, qui est une autre réponse —
la donner ici sous le même nom serait la faire passer pour celle-ci.

**Tirer au hasard** s'arme, parce que c'est cher partout : `ORDER BY RANDOM()`
fait trier toute la table (filtrée) par la base, et l'échantillonnage de DSS
(`sampling`, `RANDOM_FIXED_NB`, la forme qu'envoie son client Python) lit tout le
dataset. Par DSS, deux précautions. Le tirage est **vérifié** : les premières
lignes sont relues — cent, peu cher — et un tirage identique aux premières
lignes est dit « échantillonnage non appliqué » plutôt que présenté comme
aléatoire ; un dataset plus court que l'aperçu est dit « le dataset entier ».
Et tirage **avec filtre** y est refusé : DSS ne documente pas s'il tire avant ou
après avoir filtré, et ces lignes-là, personne ne saurait les décrire.

**Choisir les colonnes** réduit la lecture (`columns` de l'endpoint, liste du
`SELECT`), pas seulement l'affichage. Les colonnes qu'un filtre nomme sont lues
quand même, puis retirées après la vérification : un filtre ne se vérifie pas
sur une colonne qui n'est pas revenue. Épingler une colonne, en revanche, n'est
qu'un arrangement de l'écran.

### Une ligne en fiche, des lignes dans un tableur

Quarante colonnes ne tiennent pas en largeur ; une ligne lue de haut en bas, si.
La fiche prend la place du tableau, qui est **masqué et non redessiné** : en
revenir le retrouve défilé là où il était. Elle suit l'ordre affiché, trié ou
non. Copier en TSV prend les lignes et colonnes affichées dans l'ordre affiché,
guillemets à la manière d'Excel, et dit combien de valeurs étaient coupées —
elles sont copiées telles qu'affichées, pas reconstituées.

### Les mêmes lignes sur deux instances

La comparaison de schéma dit si deux tables ont la même forme ; celle-ci dit si
elles tiennent les mêmes lignes. Elle ne peut pas lire deux tables entières :
elle lit les mêmes cent lignes de chaque côté — **triées par la clé** quand les
deux bases peuvent être interrogées, pour qu'elles couvrent les mêmes clés — et
les rapproche par une **clé**. La clé proposée est la première colonne qui, sur
les lignes lues, n'est jamais vide et jamais deux fois la même ; elle se change.

Une clé lue d'un seul côté n'est pas encore une ligne absente : l'autre côté peut
simplement ne pas l'avoir rendue parmi ses cent premières, ou la tenir avec une
valeur qui ne passe plus le filtre. Chacune est donc **cherchée de l'autre
côté**, sans filtre (un terme `in` sur la clé), et seule une clé que l'autre
côté, interrogé, n'a pas est dite « seulement ici ». Si la recherche échoue, la
ligne reste « non vérifiée », jamais « absente ». Les colonnes d'un seul côté ne
sont pas comparées et sont nommées ; deux nombres s'égalent comme nombres
(`1721.7` = `1721.70`) seulement si le schéma les déclare numériques.

Chaque étape lit les deux instances **à la fois** — ce sont deux serveurs, et
chaque étape attend de toute façon le plus lent : à 100 ms par appel, la
comparaison passe de 1,6 s à 0,9 s (0,7 s quand la clé est donnée, puisqu'il
n'y a plus de première lecture pour la choisir).

Le démo sert une instance `prod` dont les tables ont dérivé de celles de `dev` :
une ligne sur quarante et une manque, un montant sur trente et un a changé.

### Exécuter une recipe sans la construire

`Exécuter` envoie la requête **telle que DSS la tient** — l'éditeur enregistre
d'abord ce qui est en attente — à l'API de requêtes de DSS (`/sql/queries/` :
démarrer, lire le flux, puis `finish-streaming`, qui rapporte une erreur
survenue après les premières lignes). Tout ce qui précède l'envoi est calculé en
Go, et chaque étape refuse plutôt que de deviner :

- **Où l'exécuter.** Sur la connexion de ses entrées, lue dans leurs
  définitions. Deux entrées sur deux connexions, ou une entrée qui n'est pas une
  table (un fichier, un bucket) : refus, avec les noms. DSS n'exécuterait pas
  cette requête d'un bloc non plus.
- **Les variables.** Remplacées comme DSS le fait (voir « Les variables »). Une
  variable sans valeur — inconnue, ou de partition — et la requête n'est **pas
  envoyée** : ce serait une autre requête que celle que DSS exécute.
- **Une lecture, et une seule.** Seules les recipes `sql_query` s'exécutent. Les
  commentaires et le `;` final sont retirés ; plusieurs instructions : voir
  « Un script » plus bas ; un texte
  qui ne commence ni par `SELECT` ni par `WITH`, ou un mot d'écriture
  (`INSERT`, `DELETE`, `DROP`…) hors des chaînes et des noms entre guillemets :
  refus. Un `WITH` peut cacher un `DELETE` en PostgreSQL, et un aperçu qui peut
  supprimer des lignes n'est pas un aperçu.
- **La limite, dans le dialecte de la base.** `LIMIT` pour Snowflake,
  PostgreSQL, BigQuery et leurs semblables ; `TOP` pour SQL Server ; `ROWNUM`
  pour Oracle ; `FETCH FIRST` pour DB2 — autour de la requête, en sous-requête.
  Le type de la base est celui du dataset d'entrée.

Quand la base **ne peut pas** être limitée — un dialecte inconnu, ou un `WITH`
ou un `ORDER BY` sous SQL Server, qui ne les accepte pas en sous-requête et
qu'il faudrait réécrire — la requête s'exécuterait en entier pour cent lignes
lues. C'est un coût qu'on choisit : le bouton **s'arme**, la raison est écrite,
et c'est le second appui qui l'envoie, comme pour le rebuild complet.

La requête réellement envoyée — variables remplacées, limite ajoutée — est sous
le tableau, repliée : c'est ce qu'on lit quand les lignes ne sont pas celles
attendues. Un résultat obtenu sur un code qui a changé depuis le dit.

L'exécution est permise sur une instance automation : c'est une lecture, et
c'est souvent là qu'on veut savoir ce que la requête rend.

**Un script s'exécute en entier, dans une seule session.** Une recipe de
plusieurs instructions n'est pas plusieurs requêtes : le `SET`, le `USE`, la
table temporaire des premières sont ce que la dernière lit, et DSS les exécute
sur une même connexion. N'en lancer qu'une, choisie, répondait à une autre
question que celle de la recipe — c'est ce que faisait la première version, par
prudence, et la prudence coûtait de ne jamais voir le résultat réel. Quand la
connexion est lue en direct, le texte part donc **d'un seul tenant** : l'API SQL
de Snowflake exécute les instructions d'une même requête dans une même session
(`MULTI_STATEMENT_COUNT` à 0, déjà posé pour le réglage de la casse), et les
lignes rendues sont celles de la dernière, comme pour DSS. Seule celle-là est
limitée à cent lignes.

Ce que le script a le droit de faire est l'affaire de son auteur : la première
version refusait tout ce qui n'était pas une lecture, un réglage de session ou
une table temporaire, et c'était décider à sa place. Rien n'est donc refusé, mais
la garde ne disparaît pas — elle change de forme. Chaque instruction est lue
**avant** l'envoi (`PrepareScript`) et celles qui peuvent changer des données
au-delà de la session sont **nommées** : `SET`, `USE`, `ALTER SESSION`, une
`CREATE TEMPORARY TABLE`, le `DROP` d'une table temporaire que ce même texte a
créée plus haut, les lectures — tout le reste, y compris le `DROP` d'une table
qu'on ne reconnaît pas, qui pourrait être une vraie. S'il y en a, le bouton
s'arme comme pour l'exécution en entier : le premier appui écrit ce qui va
être exécuté, le second le fait, et le serveur ne part que sur `writes: true`.
Une écriture acceptée le reste d'une question de plus (la requête qui ne peut
pas être limitée), pour ne pas demander deux fois la même chose. La dernière
instruction est limitée à cent lignes quand c'est une lecture, envoyée telle
quelle sinon. Le pied du panneau dit alors « exécuté tel quel », jamais « lecture
seule » ; sans écriture, « rien d'écrit durablement » : une table temporaire
meurt avec la session.

Par DSS, on ne fait pas la même chose : son API de requête en lance une, sur une
connexion qu'elle choisit, et ne dit pas de quelle instruction viennent les
lignes. Envoyer le script entier et espérer relèverait de la devinette, avec un
résultat faux comme échec silencieux. Les instructions y sont listées, on en
choisit une, et le panneau dit pourquoi — et que la lecture directe, elle, les
exécute à la suite.

**Le résultat monte du bas de l'éditeur, pas à la place du code.** Il prenait
d'abord la place du code, comme la comparaison, pour la même raison de largeur.
Mais on lit des lignes *contre* la requête qui les a produites, et la chose
qu'on fait ensuite est corriger la requête : basculer entre les deux à chaque
essai cachait toujours la moitié de la question. Il a eu ensuite un panneau
à lui, sous le canvas, à gauche de l'éditeur — et c'était un second panneau à
côté du premier, qui prenait au graphe la largeur qu'on lui avait laissée et
qu'on devait relier à l'éditeur du regard. Le résultat est maintenant un volet
**dans la colonne de l'éditeur**, au-dessus de son pied : le code lui cède de
la place au lieu d'être recouvert, `Exécuter` reste sous la main, et le volet
et l'éditeur se ferment, s'élargissent et se déplacent ensemble (`--slot-w`,
sans écouteur). Sa hauteur est une part de l'éditeur tant qu'on n'en a pas tiré
une ; c'est lui qui rétrécit quand les bandes de variables et de remarques
prennent déjà leur place, et le code garde un minimum.

## Les variables

Une recipe SQL de DSS n'exécute pas le texte qu'on lit : `${date_arrete}` y est
remplacé avant de partir vers la base, par une valeur qui vient de l'une de trois
portées — les locales du projet, ses standard, celles de l'instance, dans cet
ordre. C'est ce qui permet à un nœud de design et à un nœud d'automation de faire
tourner la même requête sur deux dates, et c'est aussi ce qui fait qu'on lit une
requête sans savoir ce qu'elle fait : la réponse est dans un autre écran, et
souvent dans deux.

### La résolution se calcule, elle ne se devine pas

La substitution est récursive : une valeur peut citer une autre variable
(`"db": "${snowflake_env}"`), et DSS la développe aussi. Sans cela la requête
partait vers Snowflake avec un `${…}` dans le nom de base. Le développement est
borné à 10 niveaux ; une variable qui se cite elle-même est refusée et nommée
plutôt que laissée à moitié remplacée.

Les variables d'instance (custom variables) ne se lisent que par
`/admin/variables/`, un 403 pour une clé qui n'est pas administrateur — le cas
de la vraie instance sondée, où `SPIDER_DB` vaut `${snowflake_env}_DB_SPIDER`.
Plutôt que de deviner, ou de renoncer au filtre côté base, la personne les
déclare par instance (`Instance.Variables`, réglages). Elles passent en dernier
dans l'ordre de recherche, étiquetées « déclarée », ne servent qu'à ce que le
client exécute lui-même et ne sont jamais écrites dans DSS ; relues à chaque
appel, hors du cache, pour qu'un enregistrement des réglages joue tout de suite.

`internal/dss/variables.go` fait la recherche en Go, dans l'ordre de DSS, et rend
pour chaque variable **la portée qui gagne et celles qu'elle masque**. Le masque
est la moitié utile : une locale qui cache une standard est exactement le cas où
l'automation ferme ses comptes à une autre date que le design, et il ne se voit
qu'en lisant les deux portées ensemble.

Trois cas n'ont pas de valeur, et chacun le dit à sa façon plutôt que de se
taire :

- **les variables d'instance** sont derrière un endpoint d'administration
  (`/admin/variables/`). La plupart des clés reçoivent un 403. Le refus est gardé
  comme une raison, pas transformé en carte vide — « aucune variable d'instance
  ne s'appelle ainsi » et « on n'a pas pu regarder » ne mènent pas à la même
  conclusion devant un `${…}` que rien ne définit ;
- **les variables de partition** (`DKU_DST_*`, `DKU_SRC_*`) dépendent de la
  partition que le build construit : aucune valeur n'existe avant ;
- **une valeur qui n'est pas du texte** — une liste, un objet — est écrite en
  JSON dans la requête, et c'est signalé : une liste collée dans un `WHERE` est
  rarement ce qu'on voulait.

`${projectKey}` est la seule variable intégrée résolue ; les autres ne le sont
pas, faute d'avoir vu ce qu'une vraie instance y met.

Seules les recipes SQL (et Hive, Impala) ont leurs variables listées : DSS ne
remplace rien dans une recipe Python, qui lit ses variables par l'API, et un
`${` y est du texte.

### La liste suit les enregistrements, pas la frappe

La bande sous le code est calculée par le serveur sur le texte que DSS tient, à
l'ouverture et à chaque enregistrement. Une variable tapée apparaît donc une
pause plus tard, avec la sauvegarde. C'est voulu : la liste dit ce que DSS
exécutera, et ce qui est encore dans le champ n'est pas ce que DSS exécutera. La
lecture des variables est gardée une minute par projet, pour qu'une rafale
d'enregistrements ne la refasse pas à chaque fois ; enregistrer les variables la
vide.

### Écrire : une portée, sur une lecture fraîche

Le panneau édite les deux portées en JSON, comme DSS. L'objet que DSS rend est
gardé entier — il porte plus que `standard` et `local` — et un enregistrement
ne remplace que la portée modifiée. Avant d'écrire, le serveur relit, et si la
portée a changé dans DSS depuis l'ouverture du panneau, il refuse (409) : écrire
reviendrait à annuler une modification que personne ici n'a vue. La comparaison
porte sur les valeurs, pas sur le texte — un réindentage n'est pas un conflit.

Le JSON est lu en Go, et une erreur dit **la ligne et la colonne**, pas un
décalage en octets. Un nombre est relu avec `UseNumber` pour qu'un entier trop
long pour un flottant soit refusé plutôt qu'arrondi en silence.

Sur une instance automation, les locales se modifient et les standard non : les
standard arrivent avec le bundle et le prochain déploiement les remplacerait.
Les locales sont justement ce que l'automation possède en propre.

L'enregistrement est manuel, comme les réglages d'un dataset : une variable
change ce que toutes les recipes SQL du projet exécutent, et la moitié d'un
objet JSON n'est pas un état à laisser dans DSS parce qu'on a marqué une pause.

## Chercher dans le code

La palette répond à « comment ça s'appelle ». La question qu'on se pose bien plus
souvent sur une vraie instance est l'autre : **où est-ce que ça apparaît** — la
vieille table dont la migration n'a jamais été finie, le filtre sur un code
statut, la jointure que tout le monde a recopiée. DSS a une recherche de
catalogue ; elle ne lit pas à l'intérieur d'une recipe. Aujourd'hui, on répond à
ça en ouvrant les recipes une par une, ou pas du tout.

C'est faisable ici parce que le code est déjà à portée : le listing des recipes
d'un projet donne leurs noms **et leurs types**, donc lesquelles sont du code, en
une requête. Le client qui en lit une pour l'éditeur en lit mille de la même
façon. `$` dans la palette les cherche toutes.

Ce passage par le listing n'est pas le premier essai. La recherche lisait
d'abord le *graphe de flow* de chaque projet, recousu en un seul — ce qui avait
été une vue, tous les projets dessinés ensemble, retirée depuis. Une sonde sur
une vraie instance a montré que ce chemin ne pouvait pas marcher : le graphe n'y
type pas ses nœuds, donc aucune recipe n'y était jugée indexable et la recherche
ne trouvait **rien du tout**. Le listing coûte une requête de moins par projet et
porte ce qui manquait.

Un projet que la clé ne peut pas lire est un trou dans toutes les recherches
suivantes, et plus aucun écran ne le dirait : il est donc nommé dans les
résultats, au même endroit que les recipes illisibles.

**L'index se construit en arrière-plan et la recherche répond de ce qui est
arrivé.** Bloquer jusqu'à ce qu'il soit complet, ce serait une minute entre une
question et son premier mot, pour une réponse parfaitement utilisable à neuf
cents recipes sur mille. D'où le compteur — « 412 recipes sur 1300 lues » — et
le fait que chaque résultat porte la couverture atteinte et les recipes
illisibles. Sans ça, une liste vide sur un index partiel et une liste vide sur un
index complet sont le même silence, et une seule des deux veut dire « ce n'est
pas là ».

Deux choix qui ont chacun une raison :

- **Sous-chaîne, pas motif.** Les requêtes auxquelles ça répond sont des noms de
  table, des noms de colonne et des littéraux. Une sous-chaîne est le seul
  comportement qu'un lecteur peut prédire sans qu'on lui dise de quelle variante
  d'expression régulière il s'agit.
- **Les lignes reviennent déjà découpées** en avant / correspondance / après,
  pas sous forme de positions. Une position comptée en octets côté Go se lit
  comme un nombre d'unités UTF-16 dans le navigateur : les deux sont d'accord
  tant que le code est en ASCII, et cessent de l'être au premier commentaire
  accentué — silencieusement, en soulignant la mauvaise moitié d'un mot.

Un résultat ouvre la recipe, en chargeant d'abord son projet quand il est dans un
projet que la fenêtre ne montre pas. `Maj`+`Entrée` les allume toutes sur le
flow, et dit combien des correspondances le flow à l'écran **ne peut pas**
contenir — parce qu'une recherche qui trouve vingt-sept recipes et n'en allume
que neuf, sans le dire, se lit comme neuf correspondances.

## Premier lancement

```sh
dku          # ou dku flow
```

Sans configuration, la fenêtre s'ouvre directement sur les **réglages**. Il y a
deux choses à renseigner :

1. **Vos instances DSS** — un nom court (`dev`, `int`, `rec`, `prod`), l'URL de
   base (sans `/public/api`) et un rôle : `design` (lecture/écriture) ou
   `automation` (lecture seule).
2. **Une clé d'API par instance.** Préférez une clé *personnelle* à une clé
   projet : elle hérite exactement de vos droits et apparaît sous votre nom dans
   les logs.

Le bouton **Tester** valide une instance sans quitter l'écran.

Si vous préférez un fichier à éditer à la main :

```sh
dku init             # écrit un config.json d'exemple et affiche son chemin
```

## Les commandes

| Commande | Ce qu'elle fait |
| --- | --- |
| `dku` / `dku flow [projet]` | Ouvre le visualiseur de flow |
| `dku settings` | Ouvre directement les réglages |
| `dku serve` | Démarre seulement le serveur local, sans fenêtre |
| `dku init` | Crée un fichier de configuration d'exemple |
| `dku instances` | Liste les instances et l'état de leurs clés |
| `dku projects` | Liste les projets accessibles |
| `dku check` | Vérifie l'accès API et les droits de duplication |
| `dku help` | Affiche l'aide |

`dku flow SINISTRES` ouvre directement le flow du projet nommé, sans passer par
l'écran d'accueil — de quoi faire un raccourci par projet. La casse n'a pas
d'importance.

Une clé déjà en majuscules — la façon dont DSS les écrit — part **en même temps**
que la liste des projets, et non après : le flow n'a pas besoin de la liste, et
l'attendre coûtait un aller-retour de plus à l'instance avant le premier
dessin. Une clé en minuscules attend la liste, puisque c'est elle qui dit quelle
casse a le projet. Si la liste échoue alors que le flow s'est ouvert, un message
le dit ; il ne recouvre pas le flow.

Et la page annonce tous ses modules d'un coup (`<link rel="modulepreload">`,
dont la liste vient des fichiers embarqués). Sans ça, le navigateur les
découvre un niveau d'import à la fois — `app.js`, puis ce qu'il importe, puis
`gutter.js` que l'éditeur importe —, et rien ne s'exécute avant que le plus
profond soit arrivé. Mesuré en Chrome headless : les modules sont tous là à
70 ms au lieu de 150.

Options communes : `-instance <nom>`, `-port <n>` (0 = port libre choisi par
l'OS), `-browser` (forcer le navigateur plutôt que la fenêtre native).

## Raccourcis clavier

| Touche | Action |
| --- | --- |
| `Ctrl` + `K` / `/` | Palette : datasets, recipes, colonnes, projets, scénarios, code et commandes |
| `Tab` (palette) | Sorte suivante — `Maj` + `Tab` la précédente |
| `Maj` + `Entrée` (palette) | Allumer sur le flow tout ce qui répond à la requête |
| `L` | Lineage amont et aval de l'objet sélectionné |
| clic sur une colonne | Suit cette colonne à travers le flow |
| `E` | Éditer le code de la recipe sélectionnée |
| `Ctrl` + `S` | Forcer la sauvegarde dans l'éditeur |
| `S` | Réglages du dataset sélectionné — ou, sur une sélection de plusieurs, le changement de leur stockage |
| `N` | Nouvelle recipe, à partir de l'objet sélectionné (ou de tous les datasets d'une sélection) |
| `Maj` + `N` | Nouveau dataset (une table qui existe déjà) |
| `Suppr` / `Retour arrière` | Supprimer l'objet sélectionné (ouvre le panneau) |
| `Maj` + clic | Ajoute ou enlève un objet de ce que compose ou supprime le panneau ouvert |
| `Ctrl` + `Entrée` | Créer, depuis n'importe où dans le composeur |
| `B` | Construire l'objet sélectionné seul |
| `Maj` + `B` | Construire ce qui a changé en amont, puis l'objet sélectionné |
| `Alt` + `B` | Tout reconstruire en amont — arme d'abord, se lance au second appui |
| `Relancer` (panneau de job) | Relancer un build terminé à l'identique |
| `F` | Ajuster le flow à l'écran |
| `A` | Scénarios du projet : ce qui tourne tout seul, et ce que ça construit |
| `R` | Recharger depuis DSS (ignore le cache) |
| `Échap` | Revenir à l'accueil |
| `T` | Thème clair / sombre |
| `Ctrl` + `,` | Réglages |

## Thème clair et thème sombre

Le bouton soleil / lune de la barre du haut (ou la touche `T`) bascule entre les
deux. L'icône affichée est celle du thème vers lequel le clic vous emmène — et
celle des réglages, à côté, est une paire de curseurs et non un engrenage : à
13 px, un engrenage est un cercle à rayons, c'est-à-dire le soleil d'à côté.

**Clair par défaut**, jusqu'à ce que vous choisissiez, et ensuite ce que vous
avez choisi, pour de bon. L'application suivait le thème du système jusqu'au
premier clic, et cela faisait dépendre le défaut d'un réglage que la plupart des
gens n'ont jamais ouvert : la moitié des bureaux où elle arrive sont sombres
parce que le système l'était, pas parce que quelqu'un l'a voulu. Un outil qu'on
lit plus qu'on ne le tape veut le fond clair par défaut ; la bascule est à une
touche pour l'autre moitié.

**Le thème d'ouverture est un réglage** (Réglages → Apparence) : clair, sombre,
celui du système, ou — par défaut — le dernier choisi, qui est le comportement
ci-dessus. Il vit dans la configuration et pas dans le navigateur, parce qu'une
fenêtre WebView2 peut perdre son profil et qu'un réglage qui ne survit pas à ça
n'en est pas un. Le serveur l'écrit sur `<html data-start-theme>` avec la page,
et le script en ligne l'applique avant le premier rendu : demandé à l'API, il
arriverait après que la page s'est peinte dans l'autre. La bascule garde son
rôle — elle change la fenêtre ouverte et devient « le dernier choisi » — et un
enregistrement des réglages qui ne touche pas au thème ne défait pas une bascule
faite depuis l'ouverture. « Celui du système » suit aussi un changement du
système en cours de route, tant qu'on n'a pas basculé à la main.

**Le thème sombre a été refait** parce qu'il était plat : ses cinq fonds,
relevés un à un sur le thème qu'il imite, ne s'écartaient que de 3,5 points de
L* chacun. C'est juste pour une barre latérale à côté d'un contenu ; c'est trop
peu pour un canvas où une carte est posée sur une zone posée sur le fond. Les
zones se fondaient dans le canvas et une carte avait le gris de la zone qui la
porte. L'échelle part toujours du même canvas, mais les barreaux du dessus
s'écartent davantage — 4,3, 9,8, 14,3, 18,1, 22,3 — et le premier écart, celui
entre le canvas et tout ce qui flotte dessus, est le plus large.

Trois choses ont suivi :

- **Le texte n'est plus blanc pur**, et ce sont les gris du dessous qui montent.
  Un thème sombre perd sa lisibilité au deuxième niveau de texte, pas au
  premier : le sous-titre d'une carte, en `--text-faint` sur `--bg-elevated`,
  était sous 3:1 ; il est à 3,35:1.
- **Une puce de recipe ne se remplit presque plus de sa couleur.** 12 % d'ambre
  sur du blanc donne du crème, sur un gris sombre ça donne du marron — la même
  valeur rendait une puce nette dans un thème et boueuse dans l'autre. La force
  du lavis et du contour est donc un token par thème (`--chip-wash`,
  `--chip-edge`) que `flow.js` lit comme les couleurs : en sombre, c'est le
  contour qui porte la teinte.
- **Une ombre ne se voit pas sur un fond sombre.** Les deux ombres du thème
  portent en plus un liseré d'un pixel en haut, le rebord éclairé qui distingue
  un panneau qui flotte d'un trou dans le canvas.

Sous Windows, la barre de titre de la fenêtre est repeinte avec le reste : elle
est dessinée par le système et non par la page, donc le front prévient le code Go
qui la recolore.

## La barre du haut quand il manque de la place

Elle porte beaucoup : l'instance, le projet, deux vues, la recherche, les
pastilles de ce qui tourne, les compteurs. Sur un vrai projet — une pastille de
lineage qui porte un nom de soixante caractères, quatre compteurs à quatre
chiffres — tout cela ne tient plus, et **ce qui manque de place doit céder du
terrain, pas déborder sur son voisin**.

L'ordre est fixé : les compteurs partent en premier, les moins utiles d'abord
(les niveaux et les zones, puis les temps, puis le bloc entier), parce que la
forme du projet ne change pas pendant qu'on travaille et que les pastilles à côté
disent ce qui se passe *maintenant*. Ils partent **entiers ou pas du tout** : un
bloc qui rétrécissait dans sa propre boîte coupait « 1200 liens » au milieu du
nombre, et un compte auquel on ne peut pas se fier vaut moins que pas de compte.
Ensuite la pastille des builds cède. Puis le bouton de recherche se resserre. En
dernier seulement, le nom du projet s'abrège. (Le nom d'objet de soixante
caractères qui faisait le plus déborder la barre — celui du lineage — n'y est
plus : voir « Ce qui est allumé se dit sur le flow ». Il reste coupé **au
milieu**, parce que `syn_t_gds_..._prepared_for_comparison` se distingue de ses
voisins par sa fin, qu'une coupe à la fin jetterait.)

Une pastille cède *à trois endroits* : l'enveloppe qui place son panneau, le
bouton, et le texte dedans. Il suffit qu'un des trois refuse pour que la barre
reparte hors de l'écran — c'est ce que faisait la pastille de comparaison, 145 px
de « dev → prod · 7 écarts » qui ne lâchaient pas un pixel.

**Et ce qui ne tient plus passe dans un menu, pas hors de l'écran.** En dessous
de 1150 px, les trois actions qui portent un mot — `Comparer`, `Durées`,
`Ajuster` — laissent la place à un bouton `⋯` ; en dessous de 1000 px, les icônes
de droite (recharger, thème, réglages) les y rejoignent. Le menu **contient
exactement ce que la barre a dû cacher** : il est construit à l'ouverture à
partir de ce qui n'est pas à l'écran, et non d'une liste tenue à la main qui se
serait désaccordée au premier réglage déplacé. Chaque entrée appuie sur le
contrôle qu'elle remplace, et rappelle son raccourci. La barre tient ainsi
entière jusqu'à **800 px** avec toutes ses pastilles allumées à la fois, et
jusqu'à 940 px avec en plus une clé de projet de trente caractères.

### Le nom du projet est revenu dans la barre

Il en était sorti une fois : « le sélecteur de projet, que la palette rend
inutile » — `Ctrl+K` trouve un projet plus vite qu'un menu déroulant qu'il
fallait ouvrir pour le lire — et le nom du projet ouvert était passé dans le
titre de la fenêtre, qui ne coûte rien à la barre.

Le titre de fenêtre répond bien à « quel est le nom de ce document », mais pas
à « lequel de mes trois onglets DSS est-ce ». Deux fenêtres ouvertes côte à
côte sur deux projets différents, une troisième partagée à l'écran en réunion :
le titre est là, mais il faut déjà savoir où regarder pour le lire. C'est le
genre de lacune qui ne se voit pas tant qu'on n'a qu'une fenêtre ouverte.

L'étiquette revient donc, mais pas le menu déroulant : un texte, pas un bouton
— ouvrir un projet reste l'affaire de la palette ou de l'accueil. Elle
s'abrège plutôt que de pousser la barre hors de l'écran, à la toute fin de
l'ordre de cession ci-dessus, et disparaît sur l'accueil puisqu'il n'y a alors
rien à nommer.

### Les vues peintes s'ouvrent sur leur réponse

`Comparer`, `Durées` et `Changements` ont d'abord allumé une **pastille** à
l'autre bout de la barre, et la liste ne s'ouvrait qu'en cliquant dessus. Deux
gestes pour lire une réponse qu'on venait de demander, et le second loin du
premier : l'œil restait sur le bouton pendant que la réponse arrivait de l'autre
côté de la fenêtre. La liste pend désormais **du bouton qui l'a demandée** et
s'ouvre tout de suite, avec la lecture en cours écrite dedans — « Lecture des
builds et des métriques… » — puis la réponse, ou l'erreur, au même endroit.

Ce que disait la pastille une fois la liste fermée — *le flow n'a pas ses
couleurs ordinaires* — c'est maintenant le bouton qui le dit, en restant
**enfoncé** tant que le flow est peint. Le bouton bascule la **liste**, pas la
peinture : la liste se ferme sur n'importe quelle pression ailleurs, et une
lecture des durées qui a pris dix secondes ne doit pas être jetée par le geste
qui voulait seulement la rouvrir. Éteindre la vue, c'est `Effacer` dans la liste,
ou `Échap` — qui ferme d'abord la liste, puis efface au second appui, une couche
à la fois comme partout ailleurs.

### Ce qui est allumé se dit sur le flow

Le lineage, `Isoler` et les impasses d'une trace de colonne ont d'abord gardé
leur pastille dans la barre, au motif qu'ils n'ont pas de bouton d'origine : ils
naissent d'un geste sur le flow, et la barre semblait le seul endroit fixe où
les dire. C'était le même défaut que celui des vues peintes, en plus discret —
« Lineage amont et aval · `int_core_i_gesp_i_releves_dossiers` » écrit à côté
du compteur d'objets, loin des cartes grisées qu'il explique et dans une barre
qui parle de l'instance et du projet, pas de ce que montre le canvas.

Ils sont maintenant **posés sur le canvas, en haut à gauche** : une seule boîte
à segments — le nom de ce qui est allumé avec sa croix, `Isoler`, les impasses
en ambre —, du même verre que le zoom et la légende en bas. En haut parce que
c'est la première chose que l'œil croise en quittant la barre ; à gauche parce
que la droite appartient aux panneaux. Le détail d'un build prend la gauche
quand il est ouvert : la boîte et le dock se décalent alors de sa largeur au
lieu de passer dessous. La boîte est placée avant le voile de chargement et les
panneaux dans la page, pour que tous deux la recouvrent.

Seule la pastille des builds reste dans la barre : un build survit au panneau
d'où il a été lancé et au projet qu'on regarde, ce n'est pas un état du canvas.

## L'emplacement de droite

Six panneaux s'y relaient — l'inspecteur, l'éditeur de recipe, les réglages de
dataset, le compositeur, la suppression, le détail d'un build — et ils **flottent
par-dessus le canvas** plutôt que de le pousser. C'est ce qui rend leur largeur
gratuite à changer, et c'est aussi ce qui a caché un défaut pendant longtemps.

### La largeur se tire, mais pas partout

L'inspecteur n'a pas de poignée, et c'est un choix plutôt qu'un oubli : ce qu'il
montre est **borné et connu** — des champs, une liste de colonnes, les étapes
d'un scénario — donc c'est à lui de prendre la largeur qu'il lui faut, ce que
fait déjà son mode scénario. Avec une exception qui confirme la règle : la
comparaison d'un scénario porte du code, et le temps qu'elle est affichée
l'inspecteur prend la largeur partagée et sa poignée. Une poignée là-dessus demanderait de régler à la
main ce que le panneau sait calculer.

Le code, lui, n'est pas borné. Une requête SQL avec trois niveaux de `CASE` n'a
pas de largeur idéale connue d'avance, et le `min(52vw, 660px)` d'origine
plafonne : sur un écran de 2560 px il en donne 660 et laisse le reste. C'est le
seul endroit de cette fenêtre où seul celui qui lit sait combien il en veut.

Une poignée n'est pas une option au sens où ce dépôt l'entend — ce n'est pas une
case dans un écran de réglages, c'est de la manipulation directe sur l'objet, et
le test qui compte, *est-ce que le défaut devient moins bon*, répond non. Ce qui
en découle :

- **Une seule largeur** pour tous les panneaux qui portent du code, écrite comme
  une variable sur `:root`. Qui élargit l'éditeur veut le diff large aussi, et
  quatre largeurs mémorisées sont quatre choses à désaccorder.
- **Le compositeur et la suppression n'en sont pas** : ce sont des formulaires
  ajustés à ce qu'ils contiennent, et leur geste est un clic sur le canvas.
- **Les bornes sont en CSS, pas en JavaScript.** `max-width: calc(100vw - 360px)`
  rattrape une largeur retenue sur un plus grand écran sans qu'aucun écouteur
  de redimensionnement ait à exister.
- **Le retour au défaut est sur la poignée** (double-clic), pas dans les
  réglages : ce qui se tire à la main se remet d'un geste au même endroit.

### Ce qui se lit d'un objet, et ce qui se voit

L'inspecteur montrait « Niveau », « Amont » et « Aval » : trois faits sur la
*place* de l'objet dans la mise en page. Un coup d'œil au flow les donne déjà —
c'est même tout ce que le flow fait — et ils tenaient la place de ce qu'aucun
écran ne montre : **où la table est vraiment**, si DSS possède ses données, à
quoi elle sert.

Ce sont les champs que `DatasetSettings` lit déjà pour le panneau de réglages,
donc rien de neuf côté serveur — mais **en résumé**, pas en entier : l'adresse
tient sur une ligne, recollée dans l'ordre où le serveur rend ses parties, du
plus large au plus précis. C'est la forme qu'on recopie dans un client SQL ou
dans un ticket, et c'est trois lignes de moins qu'une par partie.

Le séparateur suit ce qu'on adresse : un point pour une table
(`ANALYTICS.DKU.EXPOSITIONS_NETTES`), une barre pour un chemin, parce que
`bucket.raw/x/` ne veut rien dire. Et le libellé est celui de la partie la plus
précise quand elle nomme seule la chose — « Table », « Chemin » ; recollés, un
bucket et un préfixe ne sont plus ni l'un ni l'autre, et la ligne dit alors
« Emplacement », ce qui est vrai des deux.

Le reste — les étiquettes, le détail du stockage, si DSS possède les données —
est dans le panneau de réglages, qui est fait pour ça. L'inspecteur répond à
« c'est quoi, où, et ce que ça coûte », pas à tout.

#### Les métriques, qui sont la bonne source

DSS calcule et garde, par dataset, la date et la durée de son dernier build, s'il
a réussi, combien d'avertissements il a levés, et combien de lignes la table
contient. C'est exactement ce que l'inspecteur cherchait ailleurs, et ça vient de
DSS lui-même plutôt que d'être reconstruit.

```
reporting:BUILD_START_DATE   Build date            2026-09-17T12:56:20.022Z
reporting:BUILD_DURATION     Build duration        4917
reporting:BUILD_SUCCESS      Built                 true
reporting:WARNING_COUNT      Build warning count   0
records:COUNT_RECORDS        Record count          19 988 262
```

**La partition est le dernier segment du chemin**, et `NP` est le nom d'un
dataset non partitionné : `/datasets/{nom}/metrics/last/NP`. C'est pour ça que
les quatre premières orthographes essayées contre une vraie instance répondaient
404, et c'est le genre de détail qui ne s'invente pas — il vient du client
Python.

La durée qui en sort a été **recoupée avec l'historique des jobs** sur le même
objet : 373 650 ms des deux côtés, à la milliseconde. Deux sources indépendantes
qui tombent d'accord, ce qui est la seule façon de croire un nombre non
documenté.

Trois précautions, toutes de la même règle :

- **Une valeur absente est absente, jamais zéro.** Un dataset dont le nombre de
  lignes n'a jamais été calculé a la métrique sans valeur, ce qui n'est pas « zéro
  ligne » — d'où les champs `…Present` à côté des nombres.
- **`BUILD_SUCCESS` dit que le dernier build a réussi, pas que la donnée est à
  jour.** Rien ici ne peut dire la seconde chose, et une ligne qui afficherait
  « à jour » à partir de ça l'inventerait. Elle dit « réussi ».
- **Une seule source par ligne.** La métrique donne la durée du dernier build de
  *cet* objet ; l'historique donne celle des vingt derniers builds du projet,
  moyenne comprise. Coller la moyenne de l'un à la dernière valeur de l'autre
  ferait une ligne qui se contredit dès qu'ils divergent.

Et elles voyagent avec la définition : le panneau qui les veut demandait déjà
`/api/dataset`, donc c'est **deux lectures dans un aller-retour** au lieu de deux.

#### Et ce que la vue Durées additionnait vraiment

L'historique couvre les vingt derniers builds du projet. Sur le démo, ça fait 28
objets sur 43 ; sur un vrai projet, 32 sur 566. Le total était donc **une
fraction d'un run présentée comme un run**, et le chemin critique la plus longue
chaîne à travers cette fraction. Mesuré : 25 min 21 s annoncées, 1 h 54 min
réelles — un facteur quatre et demi, sur le chiffre autour duquel on planifie
une nuit de calcul.

Deux choses en sont sorties, et la première compte plus que la seconde.

**La couverture est écrite, toujours.** « 28 objets datés, ceux que les 11
derniers builds ont touchés. Le reste du projet — 15 objets — n'y était pas : ce
total ne couvre pas un run complet. » C'est la phrase que la règle du dépôt
demandait depuis le début et qui manquait.

**Et les métriques sont lues d'office.** Il n'existe pas de lecture en gros —
`/projects/{clé}/metrics/last` et ses variantes répondent 404 — donc c'est une
requête par dataset, et c'est cher. Ça reste le défaut : un total juste qui se
fait attendre vaut mieux qu'un total faux qui arrive vite, et personne ne
devrait avoir à demander que le chiffre affiché soit le bon. La phrase devient
« 43 objets datés : 28 par les 11 derniers builds, 15 par leurs métriques. »

Ce n'est pas le défaut de l'endpoint pour autant. L'inspecteur lit les mêmes
durées en silence à chaque sélection, et il n'a pas besoin des métriques — il
tient déjà celle de l'objet qu'il montre, par sa définition. Cinq cents lectures
déclenchées par un clic sur une carte seraient un coût que personne n'a demandé,
donc la vue Durées passe `deep=1` et lui non.

Un objet déjà daté par l'historique le reste : les deux sources s'accordent, et
l'historique est la plus riche des deux — il porte une moyenne et un maximum là
où une métrique porte une valeur. C'est aussi pourquoi une ligne venue d'une
métrique dit « dernier build, d'après sa métrique » au lieu d'une moyenne :
`MeanMS` reste à zéro plutôt que de répéter la dernière valeur, ce qui
présenterait une mesure comme une moyenne de mesures.

#### Quand l'instance ne dit rien

Une sonde en lecture sur un vrai projet a réglé trois questions d'un coup. Le
graphe de flow ne porte **aucun état de build** — un noeud y tient cinq champs,
`fullId`, `ref`, `type`, `predecessors`, `successors`, et c'est tout. Les trois
endpoints qui pourraient le rendre (`/flow/state/`, `/flow/build-state/`,
`/flow/recipes-and-datasets-state/`) répondent **404**. Et le listing des
datasets ne porte pas de date de build non plus : seulement `versionTag.
lastModifiedOn`, qui date la *définition* et pas les données.

Deux conséquences, et la seconde était un vrai défaut.

**L'absence se dit.** Une ligne qui disparaît se lit « rien à signaler », et ce
n'est pas ce qui se passe : l'inspecteur écrit « non rendu par cette instance »,
dans la couleur des choses qu'on n'a pas pu lire. C'est un fait sur l'instance
et pas sur l'objet — ou bien DSS répond l'état, ou bien il ne le répond pour
personne — donc il se calcule une fois au chargement du flow.

**Et la date de build vient alors des jobs.** Le dernier job qui a écrit un
objet dit quand, et c'est la même date par un autre chemin. Encore fallait-il
que les deux se reconnaissent : sur l'instance sondée, une activité de job nomme
sa cible `SPIDER.rst_r_spider_t_noeuds`, préfixée de son propre projet, pendant
que le flow nomme le même objet sans préfixe et n'en met un que pour les objets
d'un *autre* projet. Les références ne correspondaient donc jamais — pas de
durée dans l'inspecteur, et la vue Durées qui ne peignait rien sur un projet
dont tous les jobs sont locaux. Le préfixe du projet courant est maintenant
retiré à la lecture.

Le démo sait servir les deux cas : `-states=false` rend le graphe sans état, ce
qu'aucun projet du démo ne faisait et ce qui rendait ce défaut invisible ici.

#### Ce que ça coûte, et quand

L'inspecteur lisait à la sélection : la définition du dataset et ses métriques
au clic, l'historique des builds au premier clic du projet. Le panneau s'ouvrait
avec la moitié de ses lignes et faisait pousser le reste une fraction de seconde
plus tard, **à chaque nouvel objet** — l'adresse, puis la durée, puis le nombre
de lignes, qui décalaient tout ce qui était dessous au moment où on le lisait.
Rendre deux fois évitait le blanc ; ça ne rendait pas la lecture stable.

Tout est désormais **déjà là à la sélection**, en deux temps décidés par ce que
chaque chose coûte :

- **La définition voyage avec le flow.** Le listing des datasets est déjà lu à
  chaque flow pour les types, et il porte chaque définition entière : en tirer
  les lignes de l'inspecteur (connexion, emplacement, description) ne coûte
  aucune requête de plus. Elles sont calculées en Go (`DatasetSettings.Details`)
  et arrivent sur le nœud, prêtes à imprimer.
- **Les métriques et l'historique sont lus pour tout le projet, tout de suite.**
  C'est une requête par dataset — cinq cents sur un vrai projet —, trop pour
  retarder l'affichage du flow, donc ce n'est pas dans sa réponse. Mais c'est
  la lecture du flow qui la **lance**, côté serveur, pendant que la page dessine ;
  la page la demande juste après (`/api/flow/details`) et attend le plus souvent
  une lecture déjà en cours. Un seul travail par projet et par instance, partagé :
  une seconde demande attend le même plutôt que d'en relancer cinq cents. Il vit
  aussi longtemps que le flow en cache, et un flow relu (`R`, un build fini, un
  enregistrement) le relance.
- Un objet d'un autre projet n'est pas dans ce listing : sa définition est lue
  avec le reste, dans le même travail.

Il reste un moment où ce n'est pas là : les quelques secondes après l'ouverture
d'un projet, avant que la lecture d'ensemble atterrisse. L'inspecteur le **dit**
— « Mesures : lecture en cours… » — plutôt que de montrer un objet sans date de
build, qui se lirait « jamais construit ». Si la lecture échoue, la même ligne
dit pourquoi, et elle reste.

La vue Durées **part de cette lecture** plutôt que d'en refaire une : son total
demande l'historique et les métriques de tous les objets, et c'est exactement ce
que le travail de l'inspecteur vient de lire. Elle l'attend s'il tourne encore —
ce sont les mêmes mille requêtes — et ne relit que ce qui avait échoué. Sur le
démo à l'échelle 40 avec 100 ms par requête : 14 s avant, 5 ms après, pour une
réponse identique à l'octet près.

#### Ce qui se lit d'avance ne passe pas devant un clic

Lire tout un projet en arrière-plan a un coût qui ne se voyait pas sur le démo,
où une requête prend une microseconde : **tout le reste attendait derrière.** Le
client DSS tient un plafond de huit requêtes en vol, et une file d'attente
premier arrivé, premier servi. Le travail de l'inspecteur y posait mille cent
lectures d'un coup ; une recipe ouverte juste après passait en mille cent
unième position. Mesuré sur le démo (`-scale 40 -latency 100ms`, 1 120 datasets) :
**14,2 s** pour ouvrir une recipe au lieu de 0,1 s — à chaque ouverture d'un gros
projet, pendant tout le temps que la lecture d'avance durait.

Deux corrections, qui ne font pas la même chose :

- **Deux voies sous le même plafond.** Une lecture d'avance (`dss.Background`)
  prend d'abord une place dans une voie de six, puis une des huit places
  communes. Il reste donc toujours deux places pour ce que quelqu'un attend, et
  il n'y a jamais plus de six lectures d'avance devant lui dans la file. La
  recipe s'ouvre en 0,10 s pendant la lecture d'ensemble. Le prix : cette
  lecture-là prend 19 s au lieu de 14, puisqu'elle a six places au lieu de huit
  — du temps que personne ne regarde.
- **Un nombre fixe d'ouvriers, pas un par dataset.** La voie d'arrière-plan a
  sa propre file, et un travail qui y dépose mille goroutines passe devant toute
  lecture d'avance qui arrive après — l'index de code, ou la relecture du même
  projet après un `R`. Huit ouvriers qui se partagent la liste n'en déposent que
  huit. Et un travail relancé par un rafraîchissement **annule** le précédent au
  lieu de le laisser courir à côté.

Sont en arrière-plan : la lecture de l'inspecteur et le remplissage de l'index
de code. Pas les scénarios : c'est une liste courte, que la palette et
l'inspecteur attendent dès l'ouverture.

#### L'objet cliqué passe devant le reste du projet

Les deux voies empêchent un clic d'attendre derrière la lecture d'ensemble ;
elles ne lui donnaient pas pour autant ce qu'il venait chercher. L'inspecteur
attendait la réponse **du projet entier** avant d'afficher les mesures d'un
seul objet, et disait « lecture en cours… » jusque-là — 38 s sur le démo à
l'échelle 40 avec 100 ms par requête, quand l'historique Git partage la voie.

L'inspecteur demande maintenant l'objet seul (`/api/flow/details?object=`)
tant que la lecture d'ensemble n'a pas atterri. Le serveur répond depuis ce que
cette lecture a déjà, ou lit ce dataset **lui-même, sur la voie de premier
plan** : 0,1 s, quel que soit son rang dans la liste. Chaque dataset est
*réclamé* par le premier qui le lit — un ouvrier de la lecture ou un clic — et
le second attend le premier au lieu de redemander à DSS : un objet cliqué n'est
lu qu'une fois, et la lecture d'ensemble attend la fin de ceux qu'un clic lui a
pris avant de se dire complète. Une recipe n'a que sa ligne de l'historique
des builds, qui est la toute première requête de la lecture ; l'objet seul
l'attend.

#### Dire ce qui se lit encore

Lire d'avance a un revers : pendant les secondes que ça prend, un panneau ouvert
trop tôt montre la moitié de ses lignes, et sans un mot sur la lecture en cours
cela se lit comme un défaut. La pastille à côté du zoom est ce mot.

- **Les lectures se comptent elles-mêmes, côté Go.** Chaque travail
  d'arrière-plan (celui de l'inspecteur, l'historique Git) porte un compteur
  atomique — un pas par dataset, un pour l'historique des builds, un par objet
  dont on lit l'historique — et `/api/flow/loading` ne fait que les lire. Aucune
  requête à DSS : la page peut demander toutes les 400 ms sans rien coûter à
  l'instance. Un flux poussé aurait demandé une connexion tenue ouverte pour
  quelques secondes de vie ; une question en mémoire est plus simple.
- **Un anneau qui compte, pas qui tourne.** L'attente du flow a un spinner
  indéterminé parce qu'on ne sait pas combien DSS prendra ; ici le serveur sait
  combien de pas il reste, et l'arc est ce nombre. Le pourcentage est en pas et
  pas en temps. Tant qu'une lecture ne connaît pas sa taille — l'historique avant
  d'avoir listé les scénarios — elle ne pèse rien, et si aucune ne la connaît,
  l'anneau redevient un quart qui tourne plutôt qu'un chiffre inventé.
- **Chaque lecture compte son tour, pas celui des autres.** L'historique Git
  attend la fin des métriques avant de lire (les deux partagent la voie de fond,
  et côte à côte chacune prenait deux fois plus longtemps). Son compteur partait
  pourtant à l'ouverture du projet : on lisait « 4 min » pour l'historique
  quand trois et demie étaient celles des métriques, et toutes les horloges du
  panneau semblaient courir ensemble alors que les lectures se suivent. Le temps
  passé en file est maintenant retiré, et pendant l'attente la ligne dit
  « après Métriques et durées » au lieu d'un temps qui ne mesure rien.
- **Les scénarios sont suivis par la page**, puisque c'est elle qui les lit (sa
  promesse suffit, sans compte). Pas l'index des colonnes : il sort du cache
  rempli par la lecture du flow, et le suivre ferait clignoter « chargé » à
  chaque ouverture.
- **Rouvrir un projet déjà lu n'affiche rien.** Si tout est fini dès la première
  question, il n'y a pas eu d'attente à signaler ; un « chargé » qui clignote
  pour un travail fait il y a une minute serait du bruit.
- **Une lecture incomplète reste.** C'est la règle des impasses : la pastille
  passe en ambre, « Lecture incomplète », et le détail nomme ce qui a manqué —
  le premier dataset illisible (l'inspecteur dit les autres, objet par objet),
  l'historique des builds, un dépôt Git illisible, une lecture arrêtée par son
  budget de cinq minutes. Elle ne s'efface pas d'elle-même.

#### Ce qui ne dépend de rien part ensemble

Sur une vraie instance, ce qui se paie est le nombre d'allers-retours mis bout à
bout, pas le nombre de requêtes. Trois panneaux attendaient des lectures qui ne
dépendaient pas l'une de l'autre, une après l'autre :

- les **réglages d'un dataset** lisaient la définition, puis les métriques,
  puis le listing de tous les datasets pour suggérer des connexions — trois
  allers-retours, dont le plus lourd en dernier, devenus un seul ;
- la **trace d'une colonne** lisait ce même listing avant de lire les recipes
  autour de la colonne, alors qu'elle ne s'en sert qu'une fois la marche
  commencée : il est lu pendant ;
- un **scénario** lisait sa définition, puis son historique.

Mesuré sur le démo à 100 ms par requête : 310 → 105 ms, 410 → 310 ms,
205 → 108 ms.

#### Un seul listing des datasets par projet

Le listing des datasets porte chaque définition entière, schémas compris : c'est
la lecture la plus lourde d'un projet, et sept endroits la voulaient — le flow
(pour les types), l'index des colonnes, les réglages d'un dataset (pour suggérer
des connexions), la trace d'une colonne, le plan de suppression, le brouillon de
création et la comparaison. Ouvrir un projet puis deux panneaux le relisait trois
ou quatre fois dans la minute.

Il est maintenant **partagé par le client DSS**, un par projet, et trois règles
le gardent juste :

- **Gardé en octets, décodé pour chaque lecteur.** Les définitions sont des
  `map`, et une création en copie une puis la dépouille ; une copie décodée
  partagée laisserait les retouches de l'un apparaître chez le suivant — et ce
  qui serait posté ensuite serait une définition que DSS n'a jamais rendue.
- **Toute écriture du client sur un projet oublie son listing**, avant et après
  l'écriture : avant, pour qu'aucune lecture commencée pendant ne passe pour
  actuelle ; après, pour qu'une lecture répondue avant que l'écriture atterrisse
  ne soit pas gardée. C'est ce qui fait qu'une création, un renommage ou une
  suppression se voient tout de suite partout.
- **Ce qui change ailleurs** — dans l'interface de DSS — n'est vu qu'au bout de
  la minute, comme le flow en cache, ou quand on recharge : `R`, un build fini ou
  un enregistrement relisent le flow avec `refresh=1`, qui relit aussi le
  listing (`dss.Fresh`).

Un lecteur qui arrive pendant une lecture l'attend au lieu d'en lancer une
autre, et celui qui l'a lancée peut partir sans faire échouer les autres. Un
échec n'est pas gardé : le lecteur suivant réessaie. Sur le démo à 100 ms par
requête, le brouillon d'une recipe passe de 100 ms à 2 ms une fois le flow
ouvert.

#### Une seule zone qui défile par panneau

Les champs avaient leur propre barre de défilement, et elle cachait la moitié de
ce qu'on venait chercher derrière quinze pixels, pendant que le panneau, lui,
avait de la place. Ils ne défilent plus : ils se comptent sur une main et se
lisent d'un coup.

Ce qui défile est la liste de colonnes, qui peut en compter cinquante, avec un
plancher d'environ six lignes — et ce plancher est **sur son conteneur, pas sur
la liste**. Posé sur la liste, c'est elle qui refusait de descendre pendant que
son conteneur était écrasé, et elle débordait par-dessus le lineage. Une colonne
flex sans plancher est écrasée à zéro avant que quoi que ce soit d'autre cède.

Reste le dernier recours : sur une fenêtre courte, tout ne tient pas, et c'est
le panneau entier qui défile — une seule barre, pour tout le contenu, plutôt que
du contenu qui déborde d'une bordure arrondie.

#### Les actions du pied sont des boutons qui en ont l'air

Le pied de l'inspecteur empilait ses actions en boutons fantômes pleine largeur
— `Réglages`, `Données`, `Ouvrir dans DSS`, `Supprimer` — et `Construire` posait
trois libellés nus côte à côte. Sans cadre, quatre lignes de texte se lisent
comme une liste de mots, pas comme des choses à presser, et le lien vers DSS
gardait le soulignement par défaut d'un `<a>`. Ils sont maintenant **encadrés**
(`--border`), centrés, sur une grille de deux colonnes séparée du reste par le
même filet que les sections voisines (`.build` est le modèle) ; l'action
principale d'une recipe, quand il y en a une, prend les deux colonnes. Ajouter
une action ne pousse plus le pied d'une ligne entière.

Restait un dataset à quatre cadres identiques en grille — `Réglages`,
`Données`, `Ouvrir dans DSS`, `Supprimer` — sous la rangée de trois de
`Construire` : sept boîtes de même poids, sans rien qui dise par où commencer,
quand la recipe en avait une principale et deux à côté. Le dataset suit
maintenant le même modèle : **une action principale, `Réglages et données`**,
pleine largeur, puis `Ouvrir dans DSS` et `Supprimer`. `Données` n'avait pas à
être un bouton à part : c'est un onglet du panneau que `Réglages` ouvre, comme
`Historique` l'est de l'éditeur, et `D` y mène toujours directement.

#### Une description n'est pas un identifiant

C'est la seule ligne en prose de l'inspecteur, et donc la seule qui ne soit pas
en fonte à chasse fixe. Le mono est là pour ce qu'on recopie — un nom de table,
un schéma, un chemin ; une phrase en mono se lit deux fois plus lentement.

### Une carte large comme son nom

Une carte faisait 210 unités quoi qu'elle porte, et le rendu coupait le nom à ce
qui restait. C'est le défaut que zoomer ne peut pas corriger : la carte et le
texte grandissent ensemble, donc le rapport entre les deux ne change jamais et
un nom coupé à 100 % l'est encore à 300 %.

La largeur d'une carte suit donc son nom, bornée en haut — au-delà, un seul
`int_r_core_spider_t_cartes_nationales_identite` fixerait la largeur de toutes
les cartes de sa colonne et de la colonne suivante, et c'est là que la
troncature au milieu reprend la main, ce pour quoi elle existe. Toutes les
cartes d'une colonne prennent la même largeur, celle de la plus exigeante :
chacune à la sienne, les bords seraient en dents de scie et les arêtes
partiraient de six abscisses différentes.

#### Mesurer un texte quand on n'a pas la police

La mise en page tourne en Go, la police vit dans le navigateur. Deux choses
rendent ça faisable, et la deuxième est celle qui compte.

La table de `internal/layout/text.go` est **mesurée, pas devinée** : l'avance de
chaque caractère d'Inter à la taille et à la graisse d'un libellé de carte, lue
dans un contexte canvas. Et elle est **calibrée à chaque requête** — la page
mesure une chaîne de référence avec la police qui a vraiment été chargée et
envoie sa largeur, le serveur met sa table à l'échelle. Sans ça, ce serait
l'erreur de la palette une deuxième fois : un nombre réglé sur les métriques
d'une machine qui coupe tous les libellés sur une autre.

La calibration ne fait **pas** partie de la clé du cache. Ce qui coûte cher est
la lecture du projet, et elle ne dépend d'aucune police : une fenêtre aux
métriques différentes refait la mise en page sur le graphe déjà en main.

#### Et les polices arrivent après

Le flow est demandé après `document.fonts.ready`, et les libellés sont remesurés
quand les polices atterrissent. Sans ces deux-là, tout est calculé avec la
police de repli : le serveur dimensionne les cartes pour une police qui ne sera
pas affichée, et le rendu coupe les noms pour une autre encore.

#### Une boîte de zone large comme son titre

J'ai d'abord cru que c'était impossible : une carte de zone écrit son titre à
une taille d'**écran** constante, donc sa taille en unités de flow devrait
grandir à mesure qu'on dézoome, et aucune boîte fixe ne pourrait la tenir.

C'est faux, et la mesure l'a montré. La taille d'écran du titre est
`min(13, 0,3 × hauteur de la boîte la plus courte × zoom)`, donc en unités de
flow elle vaut `0,3 × cette hauteur` — **constante, quel que soit le zoom**,
tant que le plafond de 13 px ne mord pas. Et cette hauteur, la mise en page la
connaît avant de placer quoi que ce soit.

Une boîte est donc au moins aussi large que son nom à cette taille-là, plus ce
que la ligne de titre dépense autour — la marge, la pastille, son écart. Le
titre ne se replie plus ni ne se coupe : `INT_OPERATIONS_ENREGISTREES` se lit
d'un bout à l'autre sur la carte, ce qui est tout ce qu'on demande à une boîte
quand les objets qu'elle contient ne sont plus lisibles.

Trois bornes, chacune pour une raison :

- **Le plafond ne borne que ce que le *nom* demande**, jamais ce que le contenu
  exige. Au premier essai il bornait les deux, et une boîte plus étroite que ce
  qu'elle tient laissait ses objets dehors — ce que les tests de mise en page
  ont attrapé immédiatement.
- **La table de largeurs est en graisse 500 et un titre de zone en 600**, d'où
  4 % de marge : une boîte un peu généreuse ne coûte rien, une trop juste ramène
  la coupure.
- Et le plafond de taille du rendu reste, en dernier recours, pour un nom si
  long que le plafond de largeur a fini par mordre.

#### Toutes les boîtes d'une colonne à la même largeur

Elles étaient centrées dans leur colonne, chacune à sa largeur. Une colonne de
boîtes de tailles différentes se lit comme un désordre ; une colonne de boîtes
alignées se lit comme une colonne. Chacune prend donc la largeur de la plus
large de sa colonne, et se pose à gauche plutôt qu'au centre — il n'y a plus de
place à répartir.

### Un nom de quarante caractères

Les noms d'une vraie instance ne ressemblent pas à ceux du démo :
`int_core_i_gesp_i_releves_dossiers` pour une table,
`NUMERO_DOSSIER_ETABLISSEMENT_REFERENT` pour une colonne. Aucun espace, et bien
plus large que la colonne qui les porte.

Le CSS avait `word-break: break-all`, qui coupe **là où la ligne finit** : d'où
`NUMERO_DOSSIER_ETABLISSEMENT_REFEREN` sur une ligne et `T` tout seul sur la
suivante. Les deux autres réponses possibles ne valent pas mieux ici — tronquer
avec des points de suspension perd le nom, qui *est* le contenu d'une liste de
colonnes ; et élargir le panneau jusqu'à ce que ça tienne, c'est renoncer à
l'écran.

La bonne coupure est celle que le nom porte déjà : **ses séparateurs**.
`softBreak()` pose un `<wbr>` après chaque `_`, `.`, `-` ou `/`, et le CSS
redescend à `overflow-wrap: break-word`, qui ne coupe plus au milieu d'un mot
qu'en dernier recours, pour un segment qui ne tiendrait toujours pas. `<wbr>` est
une *occasion* de couper et pas un caractère : un copier-coller rend le nom
intact, ce qu'un trait d'union conditionnel ne garantit pas.

Deux choses en découlent :

- **La ligne « Identifiant » ne s'affiche que quand elle dit autre chose que le
  titre.** Sur un objet du projet courant, les deux sont le même mot, et cette
  ligne volait deux lignes de hauteur pour le répéter. Elle revient pour un objet
  d'un autre projet, où l'identifiant porte la clé de projet devant.
- **Le démo a appris ce cas.** Il n'avait que des noms courts, donc le défaut n'y
  était pas visible : `RISQUE` porte maintenant une table au nom de trente-cinq
  caractères et des colonnes en majuscules, ce qui est la seule façon d'empêcher
  que ça revienne.

### Le cadrage doit savoir ce qui est caché

Les panneaux couvrent le canvas, donc cadrer au milieu de `viewW` pose l'objet
**derrière celui qui est ouvert** — au moment exact où on vient de le chercher.
C'était visible sur les scénarios : allumer « Build nocturne » cadrait ses quatre
objets sur toute la largeur, et deux d'entre eux se retrouvaient sous le panneau
une fraction de seconde plus tard.

Donc le cadrage — `fit`, `centerOn`, `zoomToMatches`, `openZone` — travaille sur
`usableW`, la part encore en vue. Seul le cadrage : l'échelle, le test de clic et
le rendu gardent le canvas entier, parce que le graphe sous le panneau est
toujours là et qu'un défilement le ramène. Et `_fitScale`, qui borne le
dézoom, aussi : un plancher qui bougerait à chaque ouverture de panneau
dézoomerait le graphe tout seul.

**La largeur est donnée à la vue comme une fonction, pas comme une valeur.**
C'est la différence qui fait que ça marche : une valeur poussée à chaque
ouverture arrive trop tard une fois sur deux, parce qu'allumer un scénario cadre
le flow dans le même tour de boucle que l'ouverture du panneau. Lue au moment du
cadrage, elle est toujours juste et aucun appelant n'a à y penser. Un premier
essai avec un `MutationObserver` sur les attributs `hidden` a échoué pour la même
raison : ses rappels sont des microtâches, donc livrés après le cadrage.

### Fermer en cliquant ailleurs

La règle existait, recopiée dans trois fichiers, et ce dépôt a déjà payé le prix
d'un comportement recopié sans son contexte. Elle est donc écrite une fois, avec
ses différences en paramètres — et il y en a deux, parce que « ailleurs » ne veut
pas dire la même chose selon ce qu'on ferme :

- **Ce qui se consulte** — les panneaux déroulants de la barre — se ferme sur une
  pression n'importe où qui ne soit ni lui ni ce qui l'ouvre.
- **Ce qui se travaille** — l'éditeur, les réglages, le détail d'un build — ne se
  ferme que sur un **clic sur le canvas**, le seul qui veut dire « je regarde le
  flow maintenant ». Le reste de la fenêtre, la barre comprise, les laisse
  tranquilles, parce qu'on y va justement pour agir sur ce qu'ils montrent.
  Un clic et pas une pression : la première version fermait à l'appui, et
  faire glisser le flow pour chercher la table que lit la requête ouverte
  refermait l'éditeur au moment précis où on s'en servait. La décision attend
  donc le relâchement, et un pointeur qui a voyagé de plus de 3 px est un
  déplacement, pas un clic. Fermer et sélectionner tombent alors sur le même
  relâchement : `morph()` met en file le second changement dans la transition
  du premier, sinon la seconde transition annulerait la première et le panneau
  sauterait.

Trois exceptions, chacune pour une raison :

- **Le compositeur et la suppression** se composent *sur* le flow. Leur geste est
  un clic sur le canvas ; les fermer là-dessus les casserait.
- **L'inspecteur** n'a besoin de rien : il suit la sélection, et une sélection
  vidée le ferme déjà.
- **Jamais sur la molette.** Ces panneaux ont leur propre barre de défilement, et
  fermer sur la molette ferme au moment où on lit.

Effet de bord utile : l'éditeur recouvrait l'inspecteur quand on cliquait un
objet en gardant du code ouvert. Il se ferme maintenant, en vidant d'abord ce
qu'il n'a pas encore enregistré, donc rien ne se perd.

### Le clic droit ne sélectionne pas

Le clic droit sélectionnait la carte au passage, pour que le menu et
l'inspecteur parlent du même objet. Le prix : l'inspecteur s'ouvrait derrière le
menu, et un `Copier le nom` laissait un panneau qu'on n'avait pas demandé. Le
clic droit est une question, pas une sélection. La carte reste marquée comme
survolée tant que le menu est ouvert — le pointeur quitte le canvas pour
l'atteindre — et seules les entrées qui agissent sur la sélection (lineage,
build, éditer, réglages, zone, supprimer…) sélectionnent la carte avant d'agir.
Ouvrir dans DSS, copier le nom ou voir un scénario laissent l'emplacement de
droite tel quel.

### Le menu d'un objet dépend de son type

Le menu d'un objet offrait les mêmes quatorze entrées partout, et grisait sur
une recipe les trois qui ne valent que pour un dataset (réglages, premières
lignes, nouvelle recipe à partir d'ici) — de même `Éditer le code` sur un
dataset. Une entrée grisée dit « pas maintenant » : sur une recipe, ce n'est
jamais. Le menu ne garde donc que ce qui vaut pour le type, comme la palette le
faisait déjà, et un objet d'un autre projet perd aussi `Changer de zone…` et
`Supprimer…`. Les builds, eux, restent grisés avec leur raison en infobulle :
qu'un objet ne se construise pas est un état qui change, pas une propriété de
son type.

### Un panneau qui se transforme

Les panneaux de droite se relayaient en basculant `hidden` : l'inspecteur
disparaissait, l'éditeur apparaissait avec son propre glissement de 6 px, et
l'œil perdait l'objet qu'il lisait — alors que rien n'avait changé que la façon
de le regarder. Le passage d'un panneau à l'autre est maintenant **une
transformation** : la boîte grandit ou rétrécit jusqu'à la taille du suivant, le
nom de l'objet et son badge glissent jusqu'à leur nouvelle place, et seul le
contenu s'échange à l'intérieur.

C'est l'API View Transitions, dans le même document, et `motion.js` en fait une
seule fonction : `morph(update)`. Un appelant dit « ce changement déplace le
siège », rien de plus ; aucun module ne sait quel panneau devient lequel. Là où
l'API manque, ou quand le système demande moins de mouvement, `morph` appelle
`update` et c'est tout — le changement est le propos, l'animation est une
décoration. Ce qu'il a fallu décider, et pourquoi :

- **Seul le siège est capturé.** Par défaut, la page entière est photographiée
  et c'est l'image qui s'anime ; le canvas se figerait donc le temps de la
  transformation, build en cours compris. La racine perd son nom pendant le
  morph, le canvas reste vivant dessous, et `::view-transition` laisse passer
  les clics.
- **Les noms ne sont posés que pendant le morph** (la classe `morphing` sur la
  racine). Un `view-transition-name` fait de son élément un contexte
  d'empilement et une racine de `backdrop-filter` ; les panneaux n'ont pas à
  l'être le reste du temps.
- **Les instantanés ne sont pas étirés.** Le comportement par défaut met l'image
  à la largeur de la nouvelle boîte en gardant ses proportions : l'inspecteur de
  310 px peint dans 660 px ressortait deux fois plus haut. Ici chaque image garde
  sa taille, calée en haut à gauche, et c'est la boîte — son fond, son contour,
  son ombre — qui porte la forme ; l'ancien contenu sort vite, le nouveau entre
  tard, parce que deux mises en page à demi opaques l'une sur l'autre se lisent
  comme un bug.
- **Le nom, à l'inverse, doit être mis à l'échelle** — 14 px dans l'inspecteur,
  13 px dans l'éditeur — et une image se met à l'échelle par sa largeur. Pris à
  la largeur du panneau, les deux titres ne se superposaient pas : on lisait le
  même nom deux fois, décalé. Pendant le morph, le titre épouse donc son texte
  (`fit-content`, et `margin-right: auto` pour que ce qui le suit dans l'en-tête
  ne bouge pas).
- **Une durée à part**, `--dur-morph` (260 ms, décélération forte). La règle
  d'une seule durée vaut pour ce qui change sur place ; une boîte qui traverse la
  moitié de la fenêtre en 130 ms se lit comme un saut.
- **On ne rend pas de promesse au navigateur.** Une transition qui attend une
  promesse gèle le rendu de la page jusqu'à ce qu'elle se résolve, et
  `closeEditor` attend l'enregistrement d'un texte modifié — des secondes sur une
  vraie instance. Ce que `update` fait avant son premier `await` est animé ; le
  reste arrive sans.
- **Le glissement d'ouverture est éteint dans un morph.** Un panneau qui sort de
  `hidden` rejoue son `slide-in`, qui se serait superposé au fondu de la
  transition ; `morph` termine ces animations-là dès que la mise à jour a eu
  lieu.

**Un seul panneau, plusieurs formes.** Ce qui précède valait d'abord pour les
cinq panneaux qui se relaient à droite. C'est devenu la règle de tout
l'emplacement : l'inspecteur est la forme de repos, et tout ce qui s'y affiche —
y compris ses propres corps, un scénario, une zone, une sélection de plusieurs —
est une forme vers laquelle il se transforme. `motion.js` nomme la forme (le
panneau visible, et pour l'inspecteur son corps et ses classes de largeur) avant
et après la mise à jour :

- **Une forme différente** est un changement de forme : la boîte voyage, 260 ms.
- **La même forme sur un autre objet** — la carte suivante, le scénario suivant
  d'une chaîne — n'est qu'un échange de contenu, en 170 ms. On le fait des
  dizaines de fois par minute en parcourant un flow ; à 260 ms il se sentirait
  comme une attente. Et c'est un fondu enchaîné simple, pas le « sortir vite,
  entrer tard » du changement de forme : décalés, les deux contenus laissaient
  la boîte vide un instant, un clignement à chaque carte. Simultanés, et mêlés
  en `plus-lighter` comme le navigateur le fait, ce que les deux côtés ont en
  commun — le cadre, la croix, les libellés — ne bouge pas du tout. Le nom ne
  voyage pas non plus : il est au même endroit, et agrandi à la largeur de
  l'autre il changeait de taille le temps de l'échange.
- **Deux corps de l'inspecteur** — une zone puis un dataset, une carte puis une
  sélection — sont deux formes, mais un seul en-tête : le corps change de
  forme, le nom reste où il est. Traité comme un changement de forme, le nom
  « Contrats » mis à la largeur de « compute_tarifs » grossissait de moitié
  pendant 260 ms ; il se fige donc comme dans un échange (`data-head="still"`).
  Il ne voyage que vers un autre panneau.
- **Depuis un emplacement vide**, pas de morph : il n'y a rien à transformer, et
  le panneau garde son entrée, qui part sur la même image au lieu d'une plus
  tard.

`morph()` exécute la mise à jour une image *après* l'appel, une fois l'ancien
état capturé. Il se place donc au bord d'un geste — un clic, une touche, une
entrée de palette ou de menu — et jamais devant du code qui relirait ce qu'il a
changé. Le canvas n'en sait rien : `FlowView.transition` est un crochet que la
page remplit avec `morph`, et le clic sur une carte passe par lui.

Deux gestes se chevauchent constamment, et c'est ce qui a demandé le plus de
soin. Presser le canvas ferme l'éditeur (un morph) ; relâcher, un dixième de
seconde plus tard, sélectionne. Une seconde transition aurait interrompu la
première, et le panneau aurait sauté à sa fin avant de repartir. Un changement
qui arrive pendant qu'un morph s'anime **le rejoint** plutôt que d'en lancer un
autre : le côté « nouveau » d'une transition est un rendu vivant, donc les
champs du nouvel objet apparaissent simplement dans la boîte en route. Seul un
changement vers une *autre* forme que celle visée interrompt celle en cours. Et
pour que ce cas reste l'exception, fermer les réglages en pressant le canvas
ramène à l'inspecteur, comme l'éditeur le faisait déjà : la sélection qui suit
y atterrit.

Un morph demandé depuis l'intérieur d'une mise à jour — sélectionner ferme un
scénario, qui se transforme de lui-même — fait partie de celui qui tourne :
en lancer un second depuis là annulerait le premier.

Tout ce qui flotte au-dessus du canvas porte la même ombre, l'inspecteur compris.
Il était le seul à ne pas en avoir, alors qu'il est la forme de repos de
l'emplacement : la boîte qui se transforme porte l'ombre des autres panneaux, et
elle apparaissait un instant sous lui à chaque clic d'une carte à la suivante.
Un panneau flottant sans ombre se lit comme collé au canvas. Les bordures fines
restent ce qui sépare les choses *à l'intérieur* d'un panneau.

Effet de bord : la croix des réglages, du compositeur et de la suppression
ramène maintenant à l'inspecteur, comme `Échap` le faisait déjà et comme la croix
de l'éditeur. Elle laissait un emplacement vide, ce qui se remarquait à peine
tant que rien n'était animé.

## Le canvas bouge au lieu de sauter

Les panneaux se transforment (voir plus haut) ; le canvas avait le même défaut
qu'eux, en plus grand. Deux mouvements, tous deux dans `flow.js`, et tous deux
coupés quand le système demande moins d'animations.

### La vue voyage

`fit`, `centerOn`, `zoomToMatches`, `openZone` et les boutons de zoom passent
par `_goTo`, qui fait **voyager** la vue au lieu de la couper. Une coupe vers une
autre partie du projet laisse l'œil sans rien à quoi se tenir : l'image est
autre, et il faut reconstituer où elle est par rapport à la précédente.

- **Le point au milieu de l'écran avance en ligne droite, l'échelle change
  géométriquement.** Interpolée linéairement, l'échelle fait tout son chemin au
  début d'un zoom avant : zoomer par quatre doit se sentir comme deux
  doublements, pas comme une embardée.
- **`scale` et les décalages disent où la vue *est*, pas où elle va.** Lus
  pendant le trajet, ils donnent l'image à l'écran, et c'est ce dont le test de
  clic a besoin. La destination est `_cam.target` — c'est d'elle que partent
  trois appuis rapides sur `+`, sinon ils feraient trois fractions d'un pas.
- **La main reprend la vue.** Un appui sur le canvas ou la molette arrête le
  voyage là où il en est. Une vue qui continue sous la main de quelqu'un qui
  essaie de la tenir est la chose la plus agaçante qu'une animation puisse faire.
- **Un flow qui arrive ne voyage pas** : il n'y a pas de vue d'avant sur lui.

### Le flow se réarrange

Un rechargement du même projet — après une création, une suppression, un
déplacement de zone — remplaçait l'image. L'objet sur lequel on travaillait
restait en place grâce à l'ancre ; tout le reste sautait. Après une création, la
question est « où est-il allé », après une isolation « lesquels sont ceux que
j'avais », et un saut ne répond à aucune des deux. `setData(flow, { morph: true })`
fait **glisser** chaque carte présente des deux côtés de son ancienne place à la
nouvelle ; les liens suivent leurs extrémités, les boîtes de zone s'étirent, ce
qui part s'efface sur place pendant la première moitié et ce qui arrive apparaît
pendant la seconde — la place d'une nouvelle carte est faite avant qu'elle y
apparaisse.

- **Rien n'est gardé dans les données du flow entre deux images.** Chaque image
  écrit les positions intermédiaires, dessine, puis réécrit les positions
  finales. Le test de clic, le cadrage et tous les appelants ne voient donc que
  la nouvelle mise en page, et aucun n'a eu à apprendre qu'une animation
  existait.
- **La caméra voyage avec les cartes, au même rythme.** La vue que l'appelant
  choisit pour le nouveau flow (l'ancre remise en place, l'objet isolé centré)
  n'est connue qu'après `setData` ; elle est lue à la première image. Comme la
  position d'un objet et les décalages avancent de la même fraction, l'objet
  tenu par l'ancre reste exactement où il était à l'écran pendant que le reste
  se range autour.
- **Les liens de longueurs différentes sont allongés par répétition, pas
  rééchantillonnés.** Un lien est une suite de courbes aux tangentes
  horizontales ; le rééchantillonner redessinerait tous les liens, dès la
  première image, avec d'autres courbures que les leurs. Un point répété est une
  courbe de longueur nulle : le lien se dessine exactement comme avant.
- **Un lien n'a pas d'opacité à lui**, il est un trait parmi d'autres dans un
  lot. Il bascule donc au lieu de s'estomper : ceux de ce qui part jusqu'au
  milieu, ceux de ce qui arrive après — chacun avec sa carte. Même chose pour
  les cartes au plus petit zoom, dessinées par lots de couleur.

C'est employé pour tout ce qui montre à nouveau le même projet : un
rechargement, l'entrée et la sortie d'une isolation, un build posé sur le flow.
Un autre projet est une autre image, et il est cadré sans voyage.

## Voir l'interface sans instance DSS

La majeure partie du travail sur l'interface n'a pas besoin de Dataiku. Un
serveur DSS synthétique est fourni pour ça :

```sh
go run ./cmd/dku-demo        # puis ouvrez l'URL affichée
```

Il génère un flow complet en mémoire — zones, schémas de datasets et recipes
comprises, y compris l'écriture d'une recipe éditée — ne parle à rien d'extérieur
au processus et ne lit aucune configuration : c'est un outil de développement,
pas une partie du produit. La création, la suppression et le rangement en zones
y **changent vraiment le flow** : c'est la seule façon de regarder ce que ces
actions font, puisque ce qu'elles produisent est une forme.

Il sait aussi **refuser un projet** — `-locked SINISTRES` le liste et répond 403
en lecture, exactement comme DSS le fait pour une clé sans READ. C'est la seule
façon de vérifier que la recherche dans le code dit ce qu'elle ne couvre pas,
sans avoir sous la main une instance qui refuse vraiment quelque chose.

Il sert **deux instances**, `dev` et `prod`, et c'est délibéré : la comparaison
entre instances ne se regarde pas sur une démo qui n'en a qu'une. `prod` porte
les mêmes projets tels qu'ils seraient quelques semaines après un déploiement —
une étape ajoutée depuis sur design y manque, un export que personne n'a nettoyé
y traîne encore, une table a été repointée, un schéma a pris une colonne et une
recipe a été réécrite en Python.

Il sert aussi une **quinzaine de builds nocturnes passés**, avec des durées
déterministes tirées du nom de chaque objet — donc la même carte de chaleur d'une
fois sur l'autre — et **inégales comme un vrai projet l'est** : deux ou trois
étapes coûtent plus que toutes les autres réunies, et ce ne sont pas celles de la
fin. Un historique où tout aurait pris quatre secondes montrerait un flow uniforme
et ne prouverait rien d'une vue dont le seul travail est de rendre le coin coûteux
évident.

Le flow qu'il sert est un petit projet d'assurance écrit comme quelqu'un
l'écrirait vraiment : une zone par étape du travail, chacune tenant sa propre
chaîne de recipes, et ce qui passe d'une zone à l'autre est la poignée de
datasets qu'une étape remet à la suivante. Sa forme compte plus que sa taille.
Une version antérieure tirait des couches au hasard et répartissait les zones
dessus en round-robin, ce qui mettait les trois quarts des dépendances *entre*
les zones — un graphe qu'aucun vrai projet n'a, et qu'aucun layout ne peut
dessiner proprement. `-scale N` répète les chaînes de chaque zone, ce qui permet
de voir le rendu à la taille d'un vrai projet sans en faire un autre genre de
graphe. `-latency 100ms` retarde chaque réponse du DSS synthétique : sans lui, le
démo répond en microsecondes, et une file de mille requêtes derrière laquelle un
clic attend quatorze secondes sur une vraie instance n'y coûte rien de visible.

**Toutes les recipes qui peuvent s'écrire en SQL en sont**, et ce qui change de
l'une à l'autre, c'est la longueur : d'une recopie de quatre lignes à cent
cinquante lignes de règles de scoring. C'est l'éditeur qu'on ouvre une recipe
pour voir, et un flow dont les recipes étaient à moitié visuelles ne lui donnait
que deux ou trois requêtes — toujours les mêmes, toujours de la même taille.
**Les colonnes d'une table sont celles de ce que la table est.** Elles étaient
distribuées par arithmétique — la position d'un dataset dans le projet décidait
lesquelles des onze qu'il recevait, modulo quatre. C'était déterministe, la seule
chose qu'on leur demandait, et ça produisait une table de référence tarifaire
portant un code d'agence, une table de garanties comptant des sinistres, et des
requêtes qui les lisaient — puisque le SQL est généré *à partir* de ces colonnes.
Un flow dont les recipes lisent des colonnes que leurs entrées n'ont aucune
raison de porter est un flow illisible, et chaque fonctionnalité construite
dessus héritait du non-sens. Un petit vocabulaire (`vocabulary.go`) donne
maintenant à chaque table les colonnes de ce qu'elle est, les clés partagées là
où deux entités sont vraiment liées — un contrat porte l'identifiant de son
client, une quittance celui de son contrat — et le reste suit tout seul, puisque
le schéma d'un dataset calculé est déjà ce que produit le `SELECT` de sa recipe.

Les requêtes sont générées à partir du flow lui-même : les entrées d'une étape
sont les tables de son `FROM`, et les colonnes qu'elle sélectionne sont celles
que les schémas de la démo donnent à ces tables. La démo répond aussi à la
question du schéma de sortie et aux réglages d'un dataset, renommage compris,
pour que ces écrans-là se regardent sans instance. Ce qui reste non-SQL est la
queue du projet de tarification — entraînement, scoring, évaluation, export :
une recipe SQL n'écrit pas un modèle, et prétendre le contraire donnerait à la
démo un flow qu'aucune instance ne peut tenir.

## Où vivent les fichiers

| | Windows | macOS / Linux |
| --- | --- | --- |
| Configuration | `%APPDATA%\dku\config.json` | `~/.config/dku/config.json` |
| Secrets | `%APPDATA%\dku\secrets.json` | `~/.config/dku/secrets.json` |
| Journal | `%APPDATA%\dku\dku.log` | `~/.config/dku/dku.log` |

`DKU_CONFIG_DIR` remplace ce répertoire — pratique pour faire cohabiter deux
configurations ou pour tester sans toucher à la vraie.

**Les clés d'API ne sont jamais écrites dans `config.json`** : elles vivent dans
`secrets.json`, chiffrées par DPAPI sous Windows (donc liées à votre compte
Windows — le fichier copié ailleurs est inutilisable). Sur les autres plateformes
il n'existe pas d'équivalent sans dépendance, les valeurs y sont en clair dans un
fichier lisible par vous seul, et l'écran de réglages le dit franchement plutôt
que de laisser croire à une protection qui n'existe pas.

Ce découpage veut dire que `config.json` ne contient que des URL et des rôles :
il se partage avec un collègue ou se versionne sans avoir à le caviarder.

**Le journal plutôt que le terminal.** La fenêtre est l'interface : un terminal
qui se remplit de lignes « ui: build … » derrière elle est du bruit que personne
n'a demandé. `dku` et `dku serve` envoient donc le journal dans `dku.log`, qui
repart vide passé 2 Mo — de quoi retrouver ce qui s'est passé le jour où quelque
chose a mal tourné, pas un fichier qui grossit pendant un an. Le terminal garde ce
sur quoi on doit agir : une erreur, l'adresse où écoute `dku serve`. Et « fenêtre
native indisponible » n'est plus dit sous macOS et Linux, où le navigateur est la
fenêtre normale et pas une nouvelle.

### Variables d'environnement

Elles sont prioritaires sur tout le reste, ce qui permet d'injecter une clé pour
une seule session sans jamais l'écrire sur le disque :

| Variable | Rôle |
| --- | --- |
| `DKU_<INSTANCE>_API_KEY` | Clé d'API (`DKU_DEV_API_KEY` pour l'instance `dev`) |
| `DKU_GITLAB_TOKEN` | Jeton GitLab |
| `DKU_CONFIG_DIR` | Répertoire de configuration alternatif |

## Tests

```sh
go test ./...        # ~70 tests : client DSS, layout, secrets, serveur, réglages
go vet ./...
```

Tout tourne hors-ligne : aucun test n'a besoin d'une instance DSS, les appels
passent par des serveurs HTTP locaux. Vous pouvez donc valider une modification
depuis n'importe quelle machine.

Une exception : `TestZZProbe` est une sonde jetable qui interroge une vraie
instance pour découvrir la forme d'un payload non documenté. Elle se saute
d'elle-même tant que `PROBE_PROJECT` n'est pas défini.

## Sécurité du serveur local

Le serveur n'écoute que sur `127.0.0.1`, sur un port choisi par l'OS. Chaque
démarrage tire un jeton de session, injecté dans la page et exigé en en-tête sur
tous les appels d'API ; les requêtes venant d'une autre origine sont refusées.
Une page web ouverte à côté dans votre navigateur ne peut donc pas se servir de
ce serveur pour parler à DSS en votre nom.

## Structure du code

```
cmd/dku/          CLI, fenêtre WebView2, DPI, console, thème de la barre de titre
internal/config/  configuration multi-instances, rôles, résolution des clés
internal/secret/  trousseau chiffré (DPAPI sous Windows)
internal/dss/     client de l'API publique DSS
internal/model/   graphe interne, découplé des payloads de l'API
internal/layout/  moteur de mise en page Sugiyama
internal/ui/      serveur HTTP local, API JSON, front embarqué (assets/)
                  assets/flow.js (rendu canvas), editor.js + highlight.js
cmd/dku-demo/     serveur DSS synthétique, pour travailler l'UI hors ligne
```

### Le partage, en une image

Un seul exécutable : il ouvre une fenêtre native — WebView2 sous Windows, WebKit
sous macOS —, sert son propre front sur `127.0.0.1` et parle à DSS. **Tout ce qui
se calcule se calcule en Go ; le navigateur peint.**

```mermaid
flowchart LR
    subgraph front["Navigateur embarqué — JavaScript natif, sans framework ni bundler"]
        direction TB
        appjs["app.js<br/>état global, barre du haut, inspecteur,<br/>menus, jobs, lineage de colonne"]
        flowjs["flow.js<br/>canvas 2D : zoom, niveaux de détail,<br/>zones, sélection"]
        mods["editor · compose · dataset · diff · timing<br/>remove · multi · zone · settings · palette · home · scenario(s)<br/>slot · dismiss · highlight · gutter · theme · api"]
        page["index.html · app.css<br/>structure des panneaux,<br/>thème Linear en tokens"]
    end

    subgraph exe["Exécutable Go — tout le calcul, et le front embarqué par go:embed"]
        direction TB
        uisrv["internal/ui<br/>serveur HTTP local, routes /api/*,<br/>garde par token, cache de flow"]
        layout["internal/layout<br/>Sugiyama : la mise en page part<br/>en coordonnées finales"]
        modelg["internal/model<br/>Graph, NodeKind<br/>découplé des payloads DSS"]
        dssc["internal/dss<br/>flow, datasets, recipes, jobs, durées,<br/>zones, comparaison, lecture du SQL"]
        conf["internal/config · internal/secret<br/>instances, rôles, clés<br/>DPAPI sous Windows"]
        uisrv --> layout --> modelg
        uisrv --> dssc
        conf --> dssc
    end

    subgraph inst["Instances DSS"]
        direction TB
        dev["dev — design node<br/>lecture et écriture"]
        prod["prod — rôle lecture seule<br/>les builds s'y lancent par scénario"]
        demo["cmd/dku-demo<br/>DSS synthétique : mute pour de vrai,<br/>/preset et /drive pour les tests"]
    end

    appjs -- "GET /api/… · X-DKU-Token" --> uisrv
    uisrv -- "JSON prêt à peindre" --> appjs
    dssc -- "REST + clé API" --> dev
    dssc -- "REST + clé API" --> prod
    dssc -. "en développement" .-> demo
```

Ce que ça donne à l'ouverture d'un projet — une requête du front, deux vers DSS,
et une mise en page calculée avant l'envoi :

```mermaid
sequenceDiagram
    participant F as Front — JS
    participant S as Serveur local — Go
    participant D as DSS
    F->>S: GET /api/flow?project=SPIDER
    par Deux lectures en parallèle
        S->>D: GET /projects/SPIDER/flow/graph/
    and
        S->>D: GET /projects/SPIDER/flow/zones/
    end
    D-->>S: graphe + zones (des zones illisibles = un flow sans bandes)
    S->>S: model.Graph → layout Sugiyama → x, y définitifs
    S-->>F: JSON : cartes placées, liens, états de build, compteurs
    F->>F: canvas.paint() — aucun calcul de position
```

Et la règle qui prime, côté écriture : **ce qu'on écrit dans DSS est ce qu'une
lecture correspondante a rendu**, avec seulement les champs modifiés remplacés —
jamais un corps construit depuis une structure Go, parce qu'une réponse DSS porte
des champs que la référence ne documente pas.

```mermaid
sequenceDiagram
    participant F as Front — JS
    participant S as Serveur local — Go
    participant D as DSS
    F->>S: PUT /api/recipe (le code tapé)
    S->>D: GET /projects/…/recipes/compute_x
    D-->>S: définition complète (map[string]any)
    S->>S: on remplace le seul champ payload
    S->>D: PUT la même définition, entière
    D-->>S: OK + schéma de sortie à revoir
    S-->>F: enregistré à 17:12 · colonnes à mettre à jour ?
```

| Où | Langage | Ce qui s'y fait |
| --- | --- | --- |
| `cmd/`, `internal/` | **Go** | tout le calcul : lecture DSS, mise en page, comparaisons, trace de colonne, durées, écritures |
| `internal/ui/assets/*.js` | **JavaScript natif** (modules ES, `go:embed`) | le rendu et les gestes : canvas, panneaux, menus, raccourcis |
| `internal/ui/assets/app.css` | **CSS** | thème Linear en tokens, un seul jeu pour les deux thèmes |
| `internal/ui/assets/index.html` | **HTML** | la structure des panneaux, rien de dynamique |

Pas de framework, pas de bundler, pas d'étape de build côté front : le binaire
Go *est* l'application, et `go build` suffit.

## Ce qu'une vraie instance répond, et ce qu'elle ne répond pas

Une sonde sur une instance de design réelle a corrigé plusieurs suppositions.
Deux méritent d'être connues parce qu'elles changent ce que la fenêtre peut
montrer.

**Le graphe de flow ne type pas ses nœuds.** Un nœud y porte `ref`, `fullId`, un
`type` qui dit seulement `COMPUTABLE_DATASET` ou `RUNNABLE_RECIPE`, et ses
voisins. Pas de `recipeType`, pas de `datasetType`. Ce qui laissait chaque recipe
sans son opération, chaque dataset sans sa connexion, la comparaison de flow sans
rien à comparer sur le type, et la recherche dans le code incapable de
distinguer une recipe SQL d'une visuelle — donc n'indexant rien.

Les listings, eux, le portent : `/recipes/` rend `python`, `sql_query`,
`sql_script`, et `/datasets/` rend la connexion. Une requête chacun, payée à
chaque flow, et le type revient. Un objet présent dans le flow et absent du
listing garde un type vide plutôt qu'un type deviné.

**L'état de build n'est rendu nulle part.** Ni sur les nœuds du graphe, ni sur
`/flow/state/`, `/flow/build-state/` ou `/flow/recipes-and-datasets-state/`, qui
répondent 404. Le client le laisse donc inconnu — ce qu'il a toujours fait, par
la règle « un objet non marqué est honnête, un objet mal marqué ne l'est pas ».
En pratique, sur cette version de DSS, les couleurs d'état ne s'allument pas et
les durées de build prennent le relais pour lire un flow. C'est une limite de
l'instance, pas du client, et elle est écrite ici pour qu'on ne la cherche pas
ailleurs.

Ce qui marche tel quel, vérifié sur un projet de 1 068 objets : le graphe et ses
1 071 arêtes, les 124 zones et leurs 1 066 objets rangés, les jobs — dont l'id
est dans `def.id` et les bornes dans `startTime`/`endTime`, que l'adaptateur
lisait déjà —, les durées, et les 11 457 colonnes de ses 566 schémas.

Une seconde sonde, sur la même instance (DSS 12.6.6, nœud de design), a lu ce
que les changements récents, les variables et l'historique Git rendent :

**La chronologie préfixe ses actions par le type de l'objet.** `RECIPE_EDIT`,
`MANAGED_FOLDER_EDIT`, `SCENARIO_EDIT` — pas `EDIT`. Lues telles quelles, elles
tombaient toutes dans « action inconnue » et la liste disait « recipe edit » au
lieu de « modifié ». Le nom affiché de l'objet est sous `details` — un dossier
s'appelle `dJXeU2ux` et s'affiche `gds_get` —, et les noms des personnes sont
dans `allContributors`, à côté des items : `u01385` est « CARLU Ludovic ». Un
objet supprimé garde son id et prend un nom suffixé de « (deleted) ». Mille
actions couvraient quatre-vingt-dix jours d'un projet partagé.

**Les variables ne portent que leurs deux portées**, et beaucoup sont des
**listes** (codes pays, motifs d'inclusion) : le cas « valeur non textuelle »
n'est pas marginal. Les variables d'instance répondent 403 à une clé
personnelle.

**L'historique Git du projet est dans l'API, sous `/git/actions/`.** Une
première sonde avait cherché `/git/log` et `/git/diff`, qui répondent 404, et en
avait conclu à tort qu'il n'existait pas. Le client Python (`DSSProjectGit`) les
appelle `/git/actions/log` (paramètres `path`, `startCommit`, `count`) et
`/git/actions/diff` (`commitFrom`, `commitTo`), et la 12.6.6 y répond :

- le log rend des `entries` — `commit`, `author` (le login), `message`
  (« Saved recipe: PROJET.nom »), `timestamp` — et un `nextCommit` pour la page
  suivante. Filtré par `path` (`recipes/x.py`, `recipes/x.json`), c'est
  l'historique d'un seul objet. **Un commit qui a servi à un bundle porte le tag
  du bundle** (`dss-bundle-PROJET-id`, avec sa date) : les déploiements se lisent
  dans le même historique ;
- le diff d'un commit (`commitFrom` seul) rend ses fichiers, avec pour chacun
  `changeType`, `oldPath`/`newPath` et un `patch` unifié ligne à ligne, plus les
  totaux de lignes.

L'archive d'un bundle exporté (`/bundles/exported/{id}/archive`) contient, elle,
la configuration du projet en fichiers telle qu'elle était à l'export.

## Endpoints non documentés

Plusieurs des endpoints utilisés ici sont appelés par le client Python de Dataiku
mais absents de la référence REST publiée : le graphe de flow, les zones de flow,
les réglages de projet, la mise à jour du schéma de sortie d'une recipe
(`/recipes/{nom}/schema-update` et `/recipes/{nom}/actions/updateOutputSchema`),
le renommage d'un dataset (`POST /projects/{clé}/actions/renameDataset`, les
deux noms dans le corps — un chemin sous `/datasets/{nom}/` paraissait aussi
plausible et répond 404 sur une vraie instance) et la création d'une
recipe (`POST /recipes/`, avec un corps `{recipePrototype, creationSettings}`,
ce que poste le `DSSRecipeCreator` du client Python) et le déplacement d'un objet
entre zones (`POST /flow/zones/{id}/items`, plus `POST /flow/zones/` pour en
créer une), et la liste des connexions d'un type
(`GET /connections/get-names?type=…`, ce qu'appelle `list_connections_names`).
Côté scénarios, la liste est documentée mais **ce qu'un scénario
est** ne l'est pas : ses réglages (`/scenarios/{id}/`), son script
(`/scenarios/{id}/payload`) et ses dernières exécutions
(`/scenarios/{id}/get-last-runs/`) sont lus défensivement, et la sonde
`ZZProbeScenarios` existe pour voir ce qu'une vraie instance en dit avant
d'écrire quoi que ce soit dessus. L'item posté est orthographié comme l'item *lu* — `objectId`,
`objectType`, `projectKey` — ce qui est la même règle de round-trip que partout
ailleurs ici.

La suppression, elle, est documentée : `DELETE /projects/{clé}/datasets/{nom}`
avec le paramètre `dropData`, et `DELETE /projects/{clé}/recipes/{nom}`. Leur forme peut
changer d'une version de DSS à l'autre, et c'est pour ça que les charges utiles
sont renvoyées telles quelles plutôt que modélisées champ par champ. Les zones
sont traitées comme de la décoration : si l'appel échoue, le flow s'affiche quand
même, sans bandes ; de même, une instance qui ne répond pas sur le schéma de
sortie laisse la sauvegarde de la recipe aussi réussie qu'elle l'était.

La chronologie d'un projet (`GET /projects/{clé}/timeline?itemCount=N`) est ce
qu'appelle le `get_timeline` du client Python ; ses items sont lus champ par
champ, et la sonde `ZZProbeTimeline` montre ce qu'une instance en rend.

Les lignes passent par deux endpoints documentés mais dont la forme de réponse
n'est pas du JSON : `GET /datasets/{nom}/data/?format=tsv-excel-header` et l'API
de requêtes `/sql/queries/` (démarrer, `…/stream`, `…/finish-streaming`). Le corps
posté pour démarrer une requête est celui du `DSSSQLQuery` du client Python ; la
sonde `ZZProbeRows` montre ce qu'une instance en dit avant d'envoyer quoi que ce
soit, et n'envoie la requête qu'avec `PROBE_RUN=1`.

`creationSettings` est laissé vide volontairement : c'est là que DSS sait créer
aussi les sorties, et ce client les crée lui-même, un endpoint à la fois, pour
qu'un échec dise laquelle des deux moitiés a eu lieu.

Pour vérifier ce qu'une instance réelle répond sur ces trois-là, les sondes de
`internal/dss/zzprobe_test.go` impriment les charges utiles sans rien écrire :

```sh
PROBE_PROJECT=MON_PROJET PROBE_RECIPE=compute_x  go test ./internal/dss -run ZZProbeSchema -v
PROBE_PROJECT=MON_PROJET PROBE_DATASET=clients   go test ./internal/dss -run ZZProbeDataset -v
PROBE_PROJECT=MON_PROJET                         go test ./internal/dss -run ZZProbeConnections -v
```

## État d'avancement

Le visualiseur de flow, les zones, le lineage, la recherche de colonnes, la
trace d'une colonne à travers le SQL, l'éditeur de recipe avec sa question de
schéma de sortie, les builds, les réglages de dataset, la création (datasets et
recipes), la suppression, le rangement en zones, la comparaison entre deux
instances, les durées de build, la palette de commandes, la recherche dans le
code, les variables du projet, l'aperçu des données, l'exécution d'une
recipe SQL, les changements récents, l'historique Git d'un objet et les
scénarios — lecture, couverture, création et comparaison —
sont utilisables. Restent posés mais pas branchés : le miroir Git / GitLab
(la configuration et l'écran de réglages existent, le code Git reste à écrire) et
les sandboxes par développeur.
