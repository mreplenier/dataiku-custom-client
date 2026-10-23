# Ouvrir dku sur Mac

Un fichier reçu par un navigateur, Teams ou Mail est mis en quarantaine, et
macOS juge alors sa signature :

| L'app est… | Ce que voit la personne |
| --- | --- |
| non signée | « est endommagé », et aucun moyen de passer outre |
| signée ad hoc (`build.sh` avec `rcodesign`, sans compte) | « Apple n'a pas pu vérifier… », puis **Ouvrir quand même** dans les réglages |
| signée Developer ID **et notarisée** | elle s'ouvre d'un double-clic |

`build.sh` signe avec [`rcodesign`](https://github.com/indygreg/apple-platform-rs/releases)
(un binaire à poser dans le `PATH`), depuis Linux comme depuis un Mac.

## Sans compte Apple : la première ouverture

1. Double-cliquer sur `dku-macos-arm64.app`, fermer le message (**Terminé**).
2. Réglages Système › Confidentialité et sécurité, tout en bas :
   **Ouvrir quand même**, puis le mot de passe du Mac.

Les fois suivantes, l'app s'ouvre directement. En une ligne, dans le Terminal :

```sh
xattr -dr com.apple.quarantine ~/Downloads/dku-macos-arm64.app
```

## Avec un compte Apple Developer : l'ouverture directe

Il faut l'Apple Developer Program (99 $ par an, à titre personnel ou au nom de
l'entreprise). Une fois pour toutes :

1. **Le certificat Developer ID Application.** Générer la clé et la demande :

   ```sh
   mkdir -p ~/.config/dku-signing && cd ~/.config/dku-signing
   openssl req -new -newkey rsa:2048 -nodes -keyout devid.key -out devid.csr \
     -subj "/CN=Votre Nom/C=FR"
   ```

   Sur developer.apple.com › Certificates › **+** › *Developer ID Application*,
   envoyer `devid.csr`, télécharger le `.cer`, puis :

   ```sh
   openssl x509 -inform der -in developerID_application.cer -out devid.pem
   # -legacy : rcodesign ne lit pas le chiffrement par défaut d'OpenSSL 3
   openssl pkcs12 -export -legacy -inkey devid.key -in devid.pem -out devid.p12
   printf '%s' 'le-mot-de-passe-du-p12' > p12.pass && chmod 600 p12.pass devid.*
   ```

   (Depuis un Mac où le certificat est déjà dans le trousseau : l'exporter en
   `.p12` depuis Trousseaux d'accès.)

2. **La clé de notarisation.** App Store Connect › Utilisateurs et accès ›
   Intégrations › Clés d'API de l'équipe, rôle *Developer*. Noter l'Issuer ID et
   le Key ID, télécharger `AuthKey_<KEY_ID>.p8`, puis :

   ```sh
   rcodesign encode-app-store-connect-api-key -o notary.json \
     <ISSUER_ID> <KEY_ID> AuthKey_<KEY_ID>.p8
   chmod 600 notary.json
   ```

Ensuite, chaque build :

```sh
DKU_MACOS_P12=~/.config/dku-signing/devid.p12 \
DKU_MACOS_P12_PASSWORD_FILE=~/.config/dku-signing/p12.pass \
DKU_NOTARY_KEY=~/.config/dku-signing/notary.json \
./build.sh mac
```

`build.sh` signe avec le runtime renforcé, envoie l'app à Apple, attend la
réponse (quelques dizaines de secondes) et agrafe le ticket dans le bundle :
l'app s'ouvre alors directement, même hors ligne. Ces fichiers sont des secrets :
ils restent hors du dépôt.
