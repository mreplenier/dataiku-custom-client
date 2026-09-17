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

Corollaire pour la **suppression et les zones** : on propose un *plan* lisible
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

`cmd/dku-demo` sert un DSS synthétique complet : trois projets de formes
différentes, des recipes SQL réelles, des builds qui progressent. Il **mute pour
de vrai** — création, suppression, changement de zone font grandir ou rétrécir le
flow — donc toute fonctionnalité d'écriture doit y être vérifiable de bout en
bout, et le démo doit apprendre le nouvel endpoint en même temps que le client.

```sh
go build -o /tmp/demo ./cmd/dku-demo && /tmp/demo -port 7799
```

L'interface se regarde en Chrome headless (`--screenshot`, `--dump-dom`), et le
démo expose `/drive` pour rejouer clics et touches. **Ne jamais annoncer un
correctif d'UI sans l'avoir mesuré** — `getBoundingClientRect` dans une sonde
jetable, avant / après.

## Conventions de langue

- Code, noms d'identifiants, commentaires, messages de commit : **anglais**.
- Textes d'interface, documentation, messages d'erreur montrés à l'utilisateur :
  **français**.

Les commentaires expliquent *pourquoi*, pas *quoi* : la contrainte, le piège, la
raison du choix. Un commentaire qui paraphrase la ligne suivante n'a pas sa place.

## Interface : le thème Linear est acquis

Le système de tokens en tête de `internal/ui/assets/app.css` — fond sombre
neutre à légère dominante bleue, bordures fines, accent violet, Inter +
JetBrains Mono, une seule durée d'animation — est un choix arrêté.

Les cinq fonds sont une **échelle** et pas cinq couleurs : chaque barreau est
environ sept points au-dessus du précédent, et c'est ce pas constant qui fait
qu'un panneau se lit *au-dessus* du canvas plutôt que comme une autre nuance de
celui-ci. Toucher un barreau veut dire toucher les cinq, et vérifier ensuite que
`--text-faint` tient toujours ses 3,2:1 sur le fond — un fond relevé coûte du
contraste à tout ce qui est posé dessus. Toute UI nouvelle réutilise les primitives
existantes (`.btn`, `.input`, `.field`, `.badge`, `.editor-*`, `.seg`) et passe
par les tokens, jamais par des valeurs littérales. Les deux thèmes doivent
continuer à marcher sans règle dupliquée.

Trois pièges qui ont chacun coûté un aller-retour :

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

Deux règles d'interaction :

- **Le menu contextuel reste court et ne défile jamais.** Une entrée par action,
  jamais une liste de longueur variable : quand il faut choisir parmi N, mettre
  une entrée qui pointe vers le contrôle. Repère : 14 entrées ≈ 450 px, ça tient.
- **Ce qui est destructeur ou coûteux s'arme au lieu de partir.** Le premier appui
  écrit ce qui va se passer, le second le fait, l'armement retombe. C'est le cas
  du rebuild complet et de la suppression.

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

Et la documentation à jour, qui est en **deux fichiers et pas un** :

- `README.md` est le **mode d'emploi**, et il tient en une page. Une
  fonctionnalité s'y ajoute en deux à quatre lignes : ce qu'elle fait, comment on
  s'en sert. Pas de justification, pas de piège, pas d'histoire — c'est ce qui
  l'avait fait enfler à mille lignes.
- `CONCEPTION.md` est le **pourquoi** : les choix, ce qu'ils ont coûté, les
  pièges qui les ont dictés. Tout ce qui commence par « parce que » va là.

Une fonctionnalité non documentée n'est pas terminée ; une fonctionnalité dont le
README explique les raisons est documentée au mauvais endroit.
