# Travailler sur ce dépôt

`dku` est un client de remplacement pour l'interface web de Dataiku DSS, porté
depuis le client Go (figé au tag `go` de ce dépôt ; ce portage vit sur `rust`, fusionné
sur `main`). Le but est une appli **full native Rust** : meilleure maîtrise de la
mémoire, plus de performance, surtout côté front. Ce n'est pas une simple réécriture : chaque portage est
l'occasion d'optimiser avec ce que Rust permet.

## Code minimal

- Le moins de code possible, lisible d'un coup d'œil.
- Pas de boilerplate incompréhensible : pas de macros maison opaques, pas de
  couches d'abstraction ni de génériques sans besoin réel, pas de trait à une
  seule implémentation.
- Un module doit se comprendre sans connaître le framework qui l'entoure.
- Écrire comme le code voisin : même densité de commentaires, mêmes noms, mêmes
  idiomes.
- Éviter les copies inutiles (`&str`, `Cow`, `Arc`) et les allocations
  intermédiaires, mais mesurer avant d'optimiser.

## Règles du portage

- Écritures en aller-retour : ne jamais perdre un champ que le code ne connaît pas.
- « Ne jamais deviner » : si une donnée du DSS est absente ou ambiguë, le dire
  plutôt que d'inventer.
- Commentaires en anglais, texte d'interface en français.
- Commits sur la branche `rust` du dépôt Go (ce dossier en est un worktree),
  messages préfixés `feat:` / `fix:`. `main` suit `rust` en avance rapide ; le Go
  reste lisible au tag `go`.
- Logique pure vérifiée par golden files (`testdata/golden`, enregistrés depuis
  Go) ; serveur HTTP vérifié par diff JSON Go/Rust sur le DSS de démo.
- rustfmt et clippy ne sont pas installés.

## Front

Natif uniquement, pas de web (ni WebView ni HTML/JS embarqué) à terme. Toolkit :
egui/eframe (wgpu), choisi sur prototypes contre iced (raisons et mesures dans le
plan). L'interface appelle `dss`/`layout` en processus, sans HTTP ni JSON entre
calcul et rendu ; l'éditeur de code est un widget maison sur le `Painter`. Le plan de migration
est dans `PLAN-MIGRATION.md` : ce qui est fait, ce qui reste, la prochaine étape.

- Aucune régression visuelle : un écran natif n'est fini qu'une fois sa
  capture comparée à celle de la page sur la démo (`tools/compare/README.md`).
  Tailles et couleurs viennent de `src/ui/assets` (app.css, *.js), jamais
  inventées ; un écart qui reste est dit et noté dans le plan.
- Les animations se portent aussi : `transition`/`animation` d'app.css sur les
  sélecteurs de l'écran, morphs de motion.js (`--dur` 130 ms, `--dur-morph`
  420 ms) ; aides communes dans `src/app/kit.rs`.
