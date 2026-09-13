# dku — client rapide pour Dataiku DSS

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
entre elles est tracé une fois. Une colonne par rang dans le graphe des zones,
les zones d'une colonne empilées : les boîtes ne peuvent pas se recouvrir, c'est
une propriété du placement et pas une vérification faite après coup.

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

**Le lineage.** Sélectionnez un objet, puis `Amont`, `Aval` ou `Les deux` dans
l'inspecteur (ou la touche `L`) : tout ce qui n'est pas dans le lineage s'efface.
Le lineage suit la sélection, donc cliquer d'objet en objet continue de répondre
à la même question. « Les deux » est l'union des deux parcours dirigés depuis
l'objet — pas un parcours du graphe non orienté, qui ramènerait tout ce qui
partage un ancêtre.

**La recherche de colonnes, et le lineage d'une colonne.** Le sélecteur
`Objets / Colonnes` à côté du champ de recherche change ce que celui-ci cherche.
En mode colonnes, les datasets qui contiennent une colonne correspondante restent
allumés, et l'inspecteur marque *quelle* colonne a répondu. L'index des schémas
est chargé à la première utilisation et mis en cache par projet.

**Cliquer sur une colonne dans l'inspecteur suit cette colonne à travers le
flow** : un dataset est sur le chemin si son schéma porte une colonne de ce nom,
une recipe si elle relie deux datasets qui la portent. C'est un suivi **par nom**,
et il faut le prendre pour ce qu'il est : une recipe SQL qui fait
`client_id AS id` arrête la piste, parce que savoir le contraire demanderait
d'analyser le code de chaque recipe dans chaque langage que DSS accepte.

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

L'écriture n'est possible que sur une instance `design`, et seulement pour les
recipes de code. Les recipes visuelles (join, group, prepare…) rangent un réglage
JSON dans le même champ : elles s'ouvrent en lecture seule, avec la raison
affichée. Les versions restent récupérables dans l'historique Git du projet DSS.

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

Options communes : `-instance <nom>`, `-port <n>` (0 = port libre choisi par
l'OS), `-browser` (forcer le navigateur plutôt que la fenêtre native).

## Raccourcis clavier

| Touche | Action |
| --- | --- |
| `Ctrl` + `K` | Palette de projets |
| `/` | Filtrer le flow |
| `L` | Lineage amont et aval de l'objet sélectionné |
| clic sur une colonne | Suit cette colonne à travers le flow |
| `E` | Éditer le code de la recipe sélectionnée |
| `Ctrl` + `S` | Forcer la sauvegarde dans l'éditeur |
| `F` | Ajuster le flow à l'écran |
| `R` | Recharger depuis DSS (ignore le cache) |
| `Échap` | Revenir à l'accueil |
| `T` | Thème clair / sombre |
| `Ctrl` + `,` | Réglages |

## Thème clair et thème sombre

Le bouton soleil / lune de la barre du haut (ou la touche `T`) bascule entre les
deux. L'icône affichée est celle du thème vers lequel le clic vous emmène.

Tant que vous n'avez rien choisi, l'application suit le thème du système — sous
Windows, le réglage « Mode application » de Windows. Dès que vous cliquez, votre
choix prend le dessus et il est retenu pour les lancements suivants.

Sous Windows, la barre de titre de la fenêtre est repeinte avec le reste : elle
est dessinée par le système et non par la page, donc le front prévient le code Go
qui la recolore.

## Voir l'interface sans instance DSS

La majeure partie du travail sur l'interface n'a pas besoin de Dataiku. Un
serveur DSS synthétique est fourni pour ça :

```sh
go run ./cmd/dku-demo        # puis ouvrez l'URL affichée
```

Il génère un flow complet en mémoire — zones, schémas de datasets et recipes
comprises, y compris l'écriture d'une recipe éditée — ne parle à rien d'extérieur
au processus et ne lit aucune configuration : c'est un outil de développement,
pas une partie du produit.

Le flow qu'il sert est un petit projet d'assurance écrit comme quelqu'un
l'écrirait vraiment : une zone par étape du travail, chacune tenant sa propre
chaîne de recipes, et ce qui passe d'une zone à l'autre est la poignée de
datasets qu'une étape remet à la suivante. Sa forme compte plus que sa taille.
Une version antérieure tirait des couches au hasard et répartissait les zones
dessus en round-robin, ce qui mettait les trois quarts des dépendances *entre*
les zones — un graphe qu'aucun vrai projet n'a, et qu'aucun layout ne peut
dessiner proprement. `-scale N` répète les chaînes de chaque zone, ce qui permet
de voir le rendu à la taille d'un vrai projet sans en faire un autre genre de
graphe.

## Où vivent les fichiers

| | Windows | macOS / Linux |
| --- | --- | --- |
| Configuration | `%APPDATA%\dku\config.json` | `~/.config/dku/config.json` |
| Secrets | `%APPDATA%\dku\secrets.json` | `~/.config/dku/secrets.json` |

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

## Endpoints non documentés

Trois des endpoints utilisés ici sont appelés par le client Python de Dataiku
mais absents de la référence REST publiée : le graphe de flow, les zones de flow
et les réglages de projet. Leur forme peut changer d'une version de DSS à
l'autre. Les zones sont traitées comme de la décoration : si l'appel échoue, le
flow s'affiche quand même, sans bandes.

## État d'avancement

Le visualiseur de flow, les zones, le lineage, la recherche de colonnes et
l'éditeur de recipe sont utilisables. Restent posés mais pas branchés : le miroir
Git / GitLab (la configuration et l'écran de réglages existent, le code Git reste
à écrire) et les sandboxes par développeur.
