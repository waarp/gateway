.. _user-webui-certificates:

############
Certificats
############

Section *Supervision*, adresse ``/webui/certificates``. L'écran s'ouvre avec
le droit de lecture sur les serveurs, sur les partenaires ou sur
l'administration ; il ne montre que les certificats des objets que
l'utilisateur a le droit de lire.

L'écran réunit tous les certificats TLS enregistrés sur la Gateway, avec leur
échéance et les objets qui les emploient. Un certificat enregistré sur
plusieurs objets n'apparaît qu'une fois. Il est en lecture seule : un
certificat s'ajoute, se remplace ou se retire sur l'objet qui le porte.

.. list-table::
   :header-rows: 1
   :widths: 20 45 35

   * - Rôle
     - Signification
     - Droit de lecture requis
   * - Présenté
     - La Gateway le présente : sa clé privée est enregistrée. Il est porté
       par un :ref:`serveur local <user-webui-servers>` ou par un compte
       distant d'un partenaire.
     - Serveurs, ou partenaires pour un compte distant
   * - De confiance
     - Reçu d'un tiers, la Gateway l'accepte. Il est porté par un
       :ref:`partenaire <user-webui-partners>` ou par un compte local d'un
       serveur.
     - Partenaires, ou serveurs pour un compte local
   * - Autorité
     - Certificat d'une :ref:`autorité d'authentification
       <user-webui-authorities>`.
     - Administration


Échéances
=========

Quatre tuiles, en tête de page, répartissent les certificats par échéance :
*Expirés*, *Sous 30 jours*, *Sous 90 jours* et *Au-delà* (les deux durées
suivent :ref:`les seuils <user-webui-certificates-thresholds>`). Chacune donne le
nombre de certificats, son état en toutes lettres (*Défaut*, *Alerte*, *À
prévoir*, *Valides*) et ce qui presse : le nombre de certificats présentés par
la Gateway, ou la prochaine échéance. Un seul tableau est affiché à la fois,
celui de la tuile sélectionnée ; à l'ouverture, c'est la première tuile qui
compte au moins un certificat.

L'échéance retenue est celle de la chaîne : quand un objet a enregistré, avec
son certificat, un certificat intermédiaire qui expire plus tôt, c'est cette
date qui classe le certificat.

.. _user-webui-certificates-thresholds:

Seuils
------

Deux seuils classent un certificat encore valide : sous le premier, 30 jours
par défaut, il est signalé en *Alerte* ; sous le second, 90 jours par défaut,
son renouvellement est *À prévoir*. Ils se règlent dans la section
``[certificates]`` du :ref:`fichier de configuration <configuration-file>`, et
les tuiles portent les valeurs en vigueur. Le tableau de bord, cet écran, les
fiches et les onglets *Authentification* suivent la même règle.

Un seuil ne couvre jamais plus qu'une part de la durée de vie du certificat :
l'alerte ne vient pas avant son dernier tiers, et *À prévoir* pas avant la fin
de son premier tiers. Un certificat émis pour 47 jours est ainsi valide ses
15 premiers jours et signalé à partir du 32\ :sup:`e`, au lieu de l'être dès
son premier jour. Avec les seuils par défaut, un certificat émis pour 135 jours
ou plus les suit tels quels.

.. list-table::
   :header-rows: 1
   :widths: 20 80

   * - Colonne
     - Contenu
   * - Certificat
     - Le sujet du certificat ; le lien ouvre sa fiche.
   * - Rôle
     - Présenté, De confiance ou Autorité.
   * - Utilisé par
     - Le premier objet qui l'emploie, avec un lien vers sa fiche, et le
       nombre des autres ; la liste complète s'affiche au survol.
   * - Émetteur
     - L'autorité qui l'a signé, ou *Auto-signé*.
   * - Échéance
     - La date de fin.
   * - Durée
     - La durée de validité, en jours.
   * - Reste
     - Le nombre de jours avant l'échéance, ou depuis celle-ci.

La :ref:`recherche <user-webui-search>` porte sur le sujet, l'émetteur et les
objets qui emploient le certificat. Les filtres retiennent un rôle, une sorte
d'objet, un protocole ou un émetteur. Le menu en fin de ligne ouvre la fiche
ou télécharge le certificat.


Fiche d'un certificat
=====================

.. list-table::
   :header-rows: 1
   :widths: 25 75

   * - Bloc
     - Contenu
   * - Échéance
     - État en toutes lettres, dates de validité (en UTC), durée de vie,
       rôle et nombre d'objets qui l'emploient.
   * - Identité
     - Sujet complet, noms couverts, émetteur, numéro de série, empreinte
       SHA-256 et type de clé.
   * - Utilisé par
     - Un tableau des objets qui l'emploient : ce qu'est l'objet, son nom
       avec un lien vers sa fiche, son protocole, à quoi le certificat y
       sert, et sa situation sur cet objet (voir ci-dessous).
   * - Chaîne de certification
     - Un tableau de la chaîne enregistrée avec le certificat : le rang de
       chaque certificat (certificat, intermédiaire, racine), son échéance
       et son état. Quand des objets ont enregistré des chaînes différentes,
       chaque chaîne nomme les objets qui l'ont enregistrée.

Un serveur ou un compte distant peut détenir plusieurs certificats. La
colonne *Situation* dit ce qu'il en est du certificat sur chaque objet qui le
présente, d'après la règle de :ref:`renouvellement d'un certificat TLS
<reference-auth-tls-renewal>` :

.. list-table::
   :header-rows: 1
   :widths: 35 65

   * - Situation
     - Signification
   * - Présenté
     - Le certificat est en vigueur et c'est lui que l'objet présente en
       premier.
   * - Remplacé
     - Le certificat est encore en vigueur, mais un certificat plus récent
       du même type de clé, qui convient aux mêmes partenaires, a pris le
       relais.
   * - Encore présenté
     - Un certificat plus récent du même type de clé passe avant lui, mais
       il reste présenté aux partenaires auxquels le plus récent ne convient
       pas : un serveur le présente pour les noms qu'il est seul à couvrir,
       un compte distant quand le partenaire n'accepte que son émetteur.
   * - À venir
     - Le certificat a été enregistré à l'avance : il prendra le relais à
       la date indiquée.
   * - Expiré
     - Le certificat n'est plus en vigueur.
   * - Présenté faute de certificat en vigueur
     - L'objet n'a aucun certificat en vigueur pour ce type de clé : il
       présente celui-ci malgré ses dates. Un certificat valide est à
       enregistrer.

Un objet qui détient des certificats de plusieurs types de clé en présente
un de chaque type : la situation nomme alors le type de clé. Un même
certificat peut être présenté par un serveur et remplacé sur un autre.

La situation n'est pas indiquée pour un certificat reçu d'un tiers ou d'une
autorité, ni pour les objets AS2, qui signent et déchiffrent avec le premier
certificat enregistré, ni pour les objets R66 tant que le certificat
historique de R66 est autorisé.

Dans le menu de la fiche, *Télécharger le certificat* remet le certificat
seul, au format PEM ;
sous une chaîne de plusieurs certificats, *Télécharger cette chaîne* la
remet en entier. La clé
privée n'est jamais affichée ni téléchargée.


.. _user-webui-certificates-replace:

Remplacer un certificat
=======================

*Remplacer le certificat*, sur la fiche et dans le menu de sa ligne, remplace
un certificat sur les objets qui l'emploient, en une fois. L'action est
proposée à qui peut modifier au moins un de ces objets. Une autorité se
remplace depuis l'écran *Autorités d'authentification*.

La page procède en deux temps :

1. Déposer le nouveau certificat, avec ses intermédiaires, en un ou plusieurs
   fichiers PEM ou par copier-coller, puis *Vérifier*. Rien n'est encore
   enregistré.
2. Lire ce que la page a relevé, choisir, puis *Valider*.

La page montre alors :

.. list-table::
   :header-rows: 1
   :widths: 30 70

   * - Bloc
     - Ce qu'il dit
   * - Certificat déposé
     - Son sujet, sa validité, et les contrôles : expiration, début de
       validité, noms et adresses couverts, échéance, type de clé. Un contrôle
       *Bloquant* empêche l'enregistrement ; *À vérifier* le laisse à votre
       appréciation.
   * - Objets qui emploient ce certificat
     - Chaque objet qui emploie le certificat, coché d'office, avec la
       situation qu'y aura le nouveau certificat. Un objet décoché garde
       l'ancien. Un objet que vous ne pouvez pas modifier, ou qui détient
       déjà le nouveau certificat, est montré sans case.
   * - Ancien certificat
     - Par défaut, le nouveau certificat prend la place de l'ancien. *Garder
       l'ancien certificat* l'enregistre à côté, sous un nom daté. Quand le
       nouveau certificat n'est pas encore valide, l'ancien est gardé
       d'office : il reste présenté jusqu'à la relève.
   * - Clé privée
     - Si le nouveau certificat a été émis pour la clé déjà enregistrée, elle
       est conservée et rien n'est demandé. Sinon, la page demande la clé
       privée du nouveau certificat. Elle n'est jamais réaffichée.

L'enregistrement est entier ou nul. Quand il ne peut pas se faire, la page
l'annonce par *Rien n'a été enregistré* et en dit la raison : un contrôle
bloquant, la clé privée à déposer, aucun objet coché, ou un refus de la
Gateway sur un objet, dont le motif est alors indiqué sur l'objet. Décochez
l'objet, ou corrigez, puis validez de nouveau.

Redéposer le même certificat avec d'autres intermédiaires met à jour sa
chaîne seule.

Les objets AS2 sont montrés sans case : ils lisent leurs certificats au
démarrage du service. Leur certificat se remplace depuis la fiche de
l'objet, et prend effet au redémarrage du service.


Export
======

*Exporter la liste* produit un fichier CSV des certificats de la liste, avec
la recherche et les filtres en cours, tous états d'échéance confondus : une
ligne par certificat, avec son rôle, son état, les objets qui l'emploient, son
émetteur, ses dates, la fin de sa chaîne, sa durée, le nombre de jours
restants et son empreinte. Le fichier est encodé en UTF-8 ; les colonnes sont
séparées par un point-virgule en français et par une virgule en anglais, et
les dates sont au format ``AAAA-MM-JJ``.


Sur le tableau de bord
======================

La case *Certificats* du :ref:`tableau de bord <user-webui-dashboard>` résume
le même relevé et mène à cet écran.
