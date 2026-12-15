.. _reference-auth-methods:

###########################
Méthodes d'authentification
###########################

========================
Authentification interne
========================

Le terme "authentification interne" correspond aux méthodes d'authentification
utilisée pour authentifier un agent externe sur la *gateway* dans l'optique
d'effectuer un transfert. Cela concerne à la fois les :term:`partenaires distants<partenaire>`,
lorsque la *gateway* agit comme client; et les :term:`comptes locaux<compte local>`,
lorsque la *gateway* agit comme serveur.

À l'heure actuelle, les formes d'authentification interne supportées dans la
*gateway* sont :

+-------------------+---------------------------+----------------------+--------------------------+----------------------------+
| Nom d'usage       | Nom du type               | Protocoles supportés | Valeur primaire attendue | Valeur secondaire attendue |
+===================+===========================+======================+==========================+============================+
| Mot de passe      | *password*                | R66, R66-TLS, HTTP,  | Un mot de passe          | N/A                        |
|                   |                           | HTTPS, SFTP, PeSIT & |                          |                            |
|                   |                           | PESIT-TLS            |                          |                            |
+-------------------+---------------------------+----------------------+--------------------------+----------------------------+
| Certificat TLS de | *trusted_tls_certificate* | HTTPS, R66-TLS &     | Un certificat TLS de     | N/A                        |
| Confiance         |                           | PeSIT-TLS            | confiance                |                            |
+-------------------+---------------------------+----------------------+--------------------------+----------------------------+
| Clé publique SSH  | *ssh_public_key*          | SFTP                 | Une clé publique SSH     | N/A                        |
+-------------------+---------------------------+----------------------+--------------------------+----------------------------+
| Certificat R66    | *r66_legacy_certificate*  | R66-TLS              | N/A                      | N/A                        |
| "legacy"          |                           |                      |                          |                            |
+-------------------+---------------------------+----------------------+--------------------------+----------------------------+

Autorité d'authentification
---------------------------

En plus des formes d'authentification spécifiées ci-dessus, la *gateway* intègre
également le concept d'*autorité d'authentification*. Une autorité d'authentification
représente un tiers de confiance auquel la *gateway* peut déléguer la vérification
de l'authentification. À l'heure actuelle, cela ne concerne que l'authentification
via certificat (TLS ou SSH).

En effet, lorsqu'un partenaire présente un certificat, pour être considéré comme
valide, le certificat doit soit avoir été renseigné à l'avance (en tant que
*trusted_tls_certificate*), soit avoir été signé par une autorité de confiance.
Par défaut, la gateway utilise la liste d'autorité de confiance fournie par l'OS
sur lequel elle est installée.

Cependant, la gateway maintient également sa propre liste d'autorité de confiance
(ou autorités d'authentification). Ainsi, tout certificat signé par une autorité
dans cette liste sera considéré comme "de confiance", et n'aura donc pas besoin
d'être renseigné à l'avance dans la gateway. Par défaut, tous les certificats
signé par ces autorités sont acceptés. Il est cependant possible de restreindre
les hôtes qu'une autorité est habilitée à certifier. Cela permet de limiter le
champ d'action d'une autorité en limitant la confiance accordée à celle-ci à
certains hôtes uniquement.

Pour l'heure, la gateway supporte les type d'autorités suivants :

+-------------------------------+----------------------+----------------------+-----------------------------------+
| Nom d'usage                   | Nom du type          | Protocoles supportés | Valeur d'identité publique        |
+===============================+======================+======================+===================================+
| Autorité de certification TLS | *tls_authority*      | HTTPS & R66-TLS      | Le certificat TLS de l'autorité   |
+-------------------------------+----------------------+----------------------+-----------------------------------+
| Autorité de certification SSH | *ssh_cert_authority* | SFTP                 | La clé publique SSH de l'autorité |
+-------------------------------+----------------------+----------------------+-----------------------------------+

========================
Authentification externe
========================

Le terme "authentification externe" correspond aux méthodes d'authentification
utilisée par la *gateway* pour s'authentifier auprès d'un agent externe dans
l'optique d'effectuer un transfert. Cela concerne à la fois les :term:`serveur locaux<serveur>`,
lorsque la *gateway* agit comme serveur; et les :term:`comptes distants<compte distant>`,
lorsque la *gateway* agit comme client.

À l'heure actuelle, les formes d'authentification externe supportées dans la
*gateway* sont :

+---------------------+-----------------------------+----------------------+--------------------------+----------------------------+
| Nom d'usage         | Nom du type                 | Protocoles supportés | Valeur primaire attendue | Valeur secondaire attendue |
+=====================+=============================+======================+==========================+============================+
| Mot de passe        | *password*                  | R66, R66-TLS, HTTP,  | Un mot de passe          | N/A                        |
|                     |                             | HTTPS, SFTP & PeSIT  |                          |                            |
+---------------------+-----------------------------+----------------------+--------------------------+----------------------------+
| Certificat TLS      | *tls_certificate*           | HTTPS, R66-TLS &     | Un certificat TLS        | Une clé privée             |
|                     |                             | PeSIT-TLS            |                          |                            |
+---------------------+-----------------------------+----------------------+--------------------------+----------------------------+
| Clé privée SSH      | *ssh_private_key*           | SFTP                 | Une clé privée SSH       | N/A                        |
+---------------------+-----------------------------+----------------------+--------------------------+----------------------------+
| Certificat R66      | *r66_legacy_certificate*    | R66-TLS              | N/A                      | N/A                        |
| "legacy"            |                             |                      |                          |                            |
+---------------------+-----------------------------+----------------------+--------------------------+----------------------------+
| Identifiants de     | *pesit_pre-connection_auth* | PeSIT & PeSIT-TLS    | Un login                 | Un mot de passe            |
| pré-connexion PeSIT |                             |                      |                          | (8 caractères max)         |
+---------------------+-----------------------------+----------------------+--------------------------+----------------------------+

=======================
Explications détaillées
=======================

Certificat R66 "legacy"
-----------------------

L'application Java Waarp-R66 Server était (et est toujours) livrée avec un
certificat de test déjà inséré dans son *keystore*. Pour des raisons de praticité,
et en raison de la difficulté requise pour insérer de nouveaux certificats dans
les *keystore* Java, accepte ce certificat lors des handshake TLS; et ce, malgré
le fait que ce certificat n'est plus valide depuis 2015.

La conséquence de tous ces éléments, est que ce certificat de test s'est retrouvé
à être utilisé en production par un certains nombre d'utilisateurs, et ce, malgré
le fait qu'il n'avait pas du tout été prévu pour. Devant cet état de fait, nous
avons donc pris la décision de continuer de permettre l'utilisation de ce
certificat "legacy" dans Waarp-Gateway afin de maintenir la compatibilité entre
les deux applications.

Par défaut, pour des raisons de sécurité, cette fonctionnalité est désactivée.
Pour l'activer, la variable d'environnement :envvar:`WAARP_GATEWAY_ALLOW_LEGACY_CERT=1`
doit être fixée au démarrage de Waarp Gateway. Une fois cela fait, le certificat R66
*legacy* peut être utilisé en attachant un :term:`identifiant<information d'authentification>`
de type *r66_legacy_certificate* au serveur ou au partenaire souhaité.

Cependant, en raison des problèmes de sécurité posés par ce choix, il est
déconseillé d'activer cette fonctionnalité si ce n'est pas absolument nécessaire.
En effet, cette exception contourne complètement la phase authentification de TLS,
et rend donc vulnérable toute connexion utilisant ce certificat à (entre autres)
une attaque de type `man-in-the-middle <https://fr.wikipedia.org/wiki/Attaque_de_l%27homme_du_milieu>`_.

Certificats TLS
---------------

Lors d'un transferts, il est possible (pour les protocoles le supportant) de
s'authentifier via l'échange de certificats TLS. Le parti souhaitant s'authentifier
(que ce soit un client ou un serveur) envoie son certificat à son partenaire, et
celui-ci vérifie que le certificat appartienne bien à l'agent souhaitant
s'authentifier.

Ainsi, pour qu'une *gateway* puisse s'authentifier via ce mécanisme, elle doit
donc posséder un certificat TLS à envoyer, ainsi que la clé privée associée à ce
certificat (pour pouvoir chiffrer les messages). Il s'agit donc de l'authentification
de type `tls_certificate`.

.. note::

   Pour pouvoir ajouter un certificat local, Gateway doit connaître l'autorité
   l'ayant signé afin de pouvoir le valider. Il faut donc soit que cette autorité
   ai été renseignée au préalable, soit qu'il s'agisse d'une autorité système.
   Les certificats auto-signés ne sont pas concernés par cette restriction.

À l'inverse, pour qu'un tier puisse s'authentifier après de la *gateway* via cette
méthode, il faut que la *gateway* puisse vérifier le certificat qui lui est envoyé.
Il y a 3 cas de figure possible dans ce cas:

- Si le certificat est auto-signé, alors il doit être préalablement attaché à
  l'entité représentant le tiers (compte ou partenaire) pour être considéré
  "de confiance" (*trusted_tls_certificate*).
- Si le certificat a été signé par une autorité publique, connue du système
  d'exploitation, alors aucune action préalable n'est requise. Le certificat
  pourra être vérifié par la *gateway* normalement.
- Si le certificat a été signé par une autorité privée, alors cette autorité
  doit être renseignée au préalable avec son certificat. Une fois cela fait, tous
  les certificats tiers signés par cette autorité pourront être utilisés.

.. note::

   Pour les certificats *serveur*, conformément à la norme TLS, il est impératif
   qu'au moins une des adresses déclarées dans les SAN du certificat corresponde
   à l'adresse publique du serveur. Sans cela, aucune connexion ne sera possible
   avec le serveur. Cela vaut à la fois pour les serveur locaux et les serveurs
   partenaires distants.

   Pour les certificats *clients*, les SAN ou le CN doivent correspondre au login
   du compte utilisé pour que Gateway puisse faire la correlation entre le compte
   et son certificat. Si ce n'est pas le cas, alors le certificat doit être
   préalablement rattaché au compte concerné pour que la correlation puisse se
   faire.

.. _reference-auth-tls-renewal:

Renouvellement d'un certificat TLS
----------------------------------

Un serveur local ou un compte distant peut détenir plusieurs certificats TLS.
À chaque connexion, Gateway présente celui qui est en vigueur à cet instant,
d'après son horloge :

- un certificat dont la validité n'a pas commencé, ou qui a expiré, n'est pas
  présenté tant qu'un autre est en vigueur ;
- quand plusieurs certificats sont en vigueur, le plus récent est présenté :
  celui dont la validité a commencé le plus tard. La comparaison se fait entre
  certificats de même type de clé (RSA, ECDSA, Ed25519).

Ce que le pair accepte passe avant les dates : un pair qui n'accepte qu'un
type de clé, ou qui demande un nom d'hôte qu'un seul certificat porte, reçoit
ce certificat, même expiré, si aucun autre ne lui convient. La relève se fait
donc avec un certificat de même type de clé et de mêmes noms que l'ancien.

Le changement se fait à la connexion suivante, sans redémarrer le service.
Une connexion déjà établie n'est pas touchée, et un pair qui reprend une
session TLS ne voit le nouveau certificat qu'à sa prochaine négociation
complète.

Pour préparer une relève, il suffit d'ajouter le nouveau certificat à côté de
l'ancien :

- si sa validité n'a pas commencé, il est enregistré et attend : l'ancien reste
  présenté jusqu'à la date de début du nouveau, qui prend alors sa place, même
  si l'ancien n'a pas encore expiré ;
- si sa validité a déjà commencé, et plus tard que celle de l'ancien, il est
  présenté dès son ajout. Un certificat déjà valide que le partenaire ne
  connaît pas encore s'ajoute donc le jour convenu avec lui.

Un certificat dont la validité n'a pas commencé n'est accepté que si l'objet
détient déjà un certificat valide ; un certificat expiré est toujours refusé.
Tant qu'un certificat attend son heure, le dernier certificat en vigueur de
l'objet ne peut pas être supprimé : il faut le remplacer, ajouter un
certificat valide, ou supprimer d'abord celui qui attend.

Le journal dit ce qu'il en est :

- au démarrage, il nomme chaque serveur et chaque compte distant qui détient
  plusieurs certificats en vigueur, avec celui qui est présenté ;
- quand aucun certificat d'un serveur n'est en vigueur, un avertissement le
  signale une fois, et une ligne dit le retour à la normale. Le serveur
  continue de présenter un certificat, que ses partenaires refuseront ;
- un transfert sortant dont le compte n'a aucun certificat en vigueur le
  signale dans son journal.

Un serveur R66 lancé avec :envvar:`WAARP_GATEWAY_ALLOW_LEGACY_CERT` n'émet pas
cet avertissement.

.. warning::

   Cette règle vaut pour la connexion TLS. La signature et le déchiffrement
   des messages AS2 utilisent le premier certificat enregistré du serveur ou
   du compte ; celui d'un serveur est lu au démarrage du service. Pour AS2,
   la relève se fait en remplaçant le certificat, puis, pour un serveur, en
   redémarrant le service.

.. note::

   Les dates sont comparées à l'horloge de la machine qui héberge Gateway. Un
   écart d'horloge avec le partenaire décale d'autant l'instant de la relève :
   mieux vaut prévoir un recouvrement entre les deux certificats.

Clés SSH
--------

Le protocole SFTP étant basé sur SSH, il est possible d'utiliser des clés SSH
pour s'authentifier lors de transferts SFTP. Pour cela, le parti souhaitant
s'authentifier envoie sa clé publique à son partenaire.

Ainsi donc, pour qu'une *gateway* puisse s'authentifier de cette manière, elle
doit avoir une clé privé, et une clé publique (cette dernière est inclue dans la
clé privée). Il s'agit donc d'une valeur d'authentification de type `ssh_private_key`.

Réciproquement, pour qu'un tier puisse s'authentifier auprès de la *gateway*, cette
dernière dois préalablement connaître la clé publique de ce tier, pour pouvoir la
valider lorsque celui-ci la lui présente. Par conséquent, une valeur de type
`ssh_public_key` doit préalablement avoir été attachée au compte de ce tier.

Certificats SSH
---------------

Pour les protocoles basés sur SSH, la *gateway* supporte également l'authentification
via certificat SSH. Au lieu de présenter une clé publique, un tiers peut, à la
place, présenter un certificat SSH. Similairement au certificats TLS, ce
certificat doit avoir été signé par une autorité de confiance pour pouvoir être
utilisé. Par conséquent, l'autorité de certification doit préalablement avoir
été renseignée à la *gateway* pour pouvoir utiliser ces certificats.

L'avantage de cette méthode par rapport au clés publique SSH généralement utilisées
est qu'elle permet de réduire nettement la pré-configuration de la *gateway*, car
il n'y a plus besoin de renseigner la clé publique de chaque nouveau partenaire.
Il suffit de renseigner la clé publique de l'autorité de certification pour permettre
l'authentification de tous les partenaires ayant été certifiés par cette autorité,
et ce, même si leur clé publique change.

Pré-connexion PeSIT
-------------------

Le protocole PeSIT inclue une étape de pré-connexion survenant avant l'établissement
même de la connexion PeSIT. Cette pré-connexion inclue notamment une étape
d'authentification supplémentaire pour le client, en plus de l'authentification
classique de PeSIT.

Lorsque la Gateway est client, ces identifiants prennent la forme d'un login et
d'un mot de passe classique (à noter que le mot de passe est protocolairement
limité à 8 caractères maximum). Ces identifiants peuvent être attachés au
compte distant utilisé pour le transfert, et, si le partenaire le demande, seront
envoyés lors de l'étape de pré-connexion.

À noter que lorsque la Gateway est serveur, il n'est pas nécessaire de renseigner
ces identifiants de pré-connexion. Pour simplifier la configuration et maximiser
la compatibilité, et cette étape étant redondante avec l'authentification
standard de PeSIT, la Gateway acceptera tous les identifiants de pré-connexion
quels qu'ils soient.