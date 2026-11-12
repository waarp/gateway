.. _configuration-file:

Fichier de configuration ``waarp-gatewayd.ini``
###############################################


.. module:: waarp-gatewayd.ini
   :synopsis: fichier de configuration du démon :program:`waarp-gatewayd`

Le fichier de configuration ``waarp-gatewayd.ini`` permet de contrôler et modifier
le comportement du démon ``waarp-gatewayd``.

Section ``[global]``
====================

.. confval:: GatewayName

   Définit le nom de Gateway. Par défaut, le nom ``waarp-gateway`` est utilisé.
   Il est cependant recommandé de donner un nom unique à chaque nouvelle instance
   pour éviter les confusions.

   Il est également possible de donner le même nom à plusieurs instances partageant
   une même base de données. Dans ce cas, les instances seront des copies les unes
   des autres (elles auront la même configuration et le même historique).

   .. warning::
      Dans une configuration avec plusieurs instances identiques, il est
      très fortement déconseillé de laisser la valeur par défaut de ``MaxTransfersOut``,
      et de fixer une limite au nombre de transferts client autorisés en parallèle
      pour une instance. En l'absence de limite, les transferts clients seront tous
      exécutés par la même instance au lieu d'être répartis sur les différentes
      instances.

Section ``[paths]``
==================

La section ``[paths]`` contient les différents chemins de Gateway.

.. confval:: GatewayHome

   Définit la racine de Waarp Gateway. Par défaut, il s'agit du dossier
   depuis lequel Waarp Gateway a été lancée. Pour cette raison il est impératif de
   changer cette valeur si Waarp Gateway n'est pas lancée depuis son dossier racine.

.. confval:: InDirectory

   .. deprecated:: 0.4.0

      Remplacé par ``DefaultInDir``

   Le dossier dans lequel sont déposés les fichiers reçus. Par défaut, la valeur
   de ``DefaultInDir`` est utilisée.

.. confval:: OutDirectory

   .. deprecated:: 0.4.0

      Remplacé par ``DefaultOutDir``

   Le dossier dans lequel les fichiers à envoyer sont cherchés. Par défaut,
   la valeur de ``DefaultOutDir`` utilisée.

.. confval:: WorkDirectory

   .. deprecated:: 0.4.0 

      Remplacé par ``DefaultTmpDir``

   Le dossier dans lequel les fichiers en cours de réception sont déposés avant
   d'être déplacés dans le ``InDirectory``. Par défaut, la valeur de ``DefaultTmpDir``
   est utilisée.

.. confval:: DefaultInDir

   Le dossier par défaut dans lequel sont déposés les fichiers reçus si le serveur
   et la règle concernés ne spécifient pas ce dossier de réception. Par défaut,
   un dossier 'in' est créé à cet effet sous la racine de Waarp Gateway.

.. confval:: DefaultOutDir

   Le dossier par défaut depuis lequel sont récupérés les fichiers à envoyer si
   le serveur et la règle concernés ne spécifient pas ce dossier d'envoi. Par
   défaut, un dossier 'out' est créé à cet effet sous la racine de Waarp Gateway.

.. confval:: DefaultTmpDir

   Le dossier par défaut dans lequel sont déposés les fichiers en cours de réception
   (avant dépôt dans le dossier de réception *in*) si le serveur et la règle
   concernés ne spécifient pas ce dossier temporaire. Par défaut, un dossier
   :file:`tmp` est créé à cet effet sous la racine de Waarp Gateway.

.. confval:: FilePermissions

   Les permissions appliquées à tous les fichiers de transferts créés par la
   Gateway. Les permissions doivent être en format octal (*0777*). Par défaut,
   les fichiers seront créés avec les permissions *0640*. Cette option est
   ineffective sous Windows, car les permissions y sont gérées différemment.

.. confval:: DirectoryPermissions

   Les permissions appliquées à tous les dossiers de transferts créés par la
   Gateway. Les permissions doivent être en format octal (*0777*). Par défaut,
   les dossiers seront créés avec les permissions *0750*. Cette option est
   ineffective sous Windows, car les permissions y sont gérées différemment.

Section ``[log]``
=================

La section ``[log]`` regroupe toutes les options qui permettent d'ajuster la
génération des traces du démon.

.. confval:: Level

   Définit le niveau de verbosité des logs. Les valeurs possibles sont :
   ``DEBUG``, ``INFO``, ``WARNING``, ``ERROR`` et ``CRITICAL``.

   Valeur par défaut : ``INFO``

.. confval:: LogTo

   Le chemin du fichier d'écriture des logs.
   Les valeurs spéciales ``stdout``, ``stderr`` et ``syslog`` permettent de
   rediriger les logs respectivement vers la sortie standard, la sortie d'erreur,
   et vers un démon syslog.

   Valeur par défaut : ``stdout``

.. confval:: SyslogFacility

   Quand :any:`LogTo` est défini à ``syslog``, cette option permet de définir
   l'origine (*facility*) du message.

   Valeur par défaut : ``local0``


Section ``[admin]``
===================

La section ``[admin]`` regroupe toutes les options de configuration des
interfaces d'administration de Gateway. Cela comprend l'interface
d'administration et l'API REST.

.. confval:: Host

   L'adresse de l'interface sur laquelle le serveur HTTP va écouter les
   requêtes faites à l'interface d'administration.

   Valeur par défaut : ``0.0.0.0``

.. confval:: Port

   Le port sur lequel le serveur HTTP doit écouter. Si la valeur ``0`` est entrée,
   un port libre sera arbitrairement choisi.

   Valeur par défaut : ``8080``

.. confval:: DisableWebUI

   Désactive l'interface Web d'administration.

.. confval:: TLSCert

   Le chemin du certificat TLS pour le serveur HTTP. Si ce paramètre n'est pas
   défini, le serveur utilisera du HTTP en clair à la place de HTTPS.

.. confval:: TLSKey

   Le chemin de la clé du certificat TLS. Si ce paramètre n'est pas défini,
   le serveur utilisera du HTTP en clair à la place de HTTPS.

.. confval:: TLSPassphrase

   Le mot de passe de la clé du certificat (si la clé est chiffrée).
   Waarp Gateway supporte uniquement les clés privées en format PEM et chiffrées
   via la méthode décrite dans la :rfc:`1423`. Une clé chiffrée avec cette méthode
   doit avoir un entête PEM ``DEK-Info``.

.. confval:: ContentSecurityPolicy

   La façon dont la politique de sécurité du contenu de l'interface
   d'administration (en-tête ``Content-Security-Policy``) est envoyée aux
   navigateurs. Les valeurs possibles sont :

   - ``report-only`` : le navigateur signale dans sa console ce que la politique
     refuserait, sans rien bloquer ;
   - ``enforce`` : le navigateur applique la politique ;
   - ``off`` : aucune politique n'est envoyée.

   La politique n'autorise que ce que le service sert lui-même (scripts, feuilles
   de style, polices, images), les images embarquées dans une feuille de style et
   les styles portés par les balises. Elle refuse les scripts et les feuilles de
   style écrits dans la page, ainsi que l'affichage de l'interface dans le cadre
   d'un autre site.

   Les autres en-têtes de sécurité (``X-Content-Type-Options``,
   ``X-Frame-Options`` et ``Referrer-Policy``) sont envoyés dans tous les cas, sur
   toutes les réponses de l'interface Web et de l'API REST.

   Valeur par défaut : ``enforce``

.. confval:: HSTSMaxAge

   La durée pendant laquelle un navigateur qui a joint l'interface
   d'administration en TLS ne doit plus joindre son hôte qu'en HTTPS (en-tête
   ``Strict-Transport-Security``). L'en-tête n'est envoyé que sur les connexions
   TLS servies par Waarp Gateway, sans ``includeSubDomains``.

   Cet en-tête engage tous les services HTTP du même nom d'hôte, quel que soit
   leur port : ne le définir que si tous sont servis en HTTPS. Exemple : ``8760h``
   pour un an. La valeur ``0`` désactive l'en-tête.

   Valeur par défaut : ``0``


Section ``[database]``
======================

La section ``[database]`` regroupe toutes les options de configuration de la
base de données de Gateway.

.. confval:: Type

   Le nom (en minuscules) du type de système de gestion de base de données utilisé.
   Les valeurs autorisées sont: ``postgresql``, ``mysql``, ``sqlite``.

   Valeur par défaut : ``sqlite``

.. confval:: Address

   L'adresse complète (URL + Port) de la base de données. Le port par défaut
   dépend du type de base de données utilisé (``5432`` pour PostgreSQL, ``3306``
   pour MySQL, aucun pour SQLite).

   Valeur par défaut : ``waarp-gateway.db``

.. confval:: Name

   Le nom de la base de donnée utilisée.

.. confval:: User

   Le nom d'utilisateur du SGBD utilisé par Gateway pour faire des requêtes.

.. confval:: Password

   Le mot de passe de l'utilisateur du SGBD.

.. confval:: TLSCert

   Le certificat TLS de la base de données. Par défaut, les requêtes n'utilisent
   pas TLS.

.. confval:: TLSKey

   La clé du certificat TLS de la base de données.

.. confval:: AESPassphrase

   Le chemin vers le fichier qui contient la clef AES utilisée pour chiffrer les
   mots de passes des comptes enregistrés dans la base de données.

   Si le fichier renseigné n'existe pas, une nouvelle clef est automatiquement
   générée et écrite à cet emplacement.

   Valeur par défaut : ``passphrase.aes``


Section ``[controller]``
========================

La section ``[controller]`` regroupe toutes les options de configuration du
:term:`contrôleur` de Waarp Gateway.

.. confval:: Delay

   La durée de l'intervalle entre chaque requête du contrôleur à la base de
   données. Les unités de temps acceptées sont : "ns", "us" (ou "µs"), "ms",
   "s", "m", "h".

   Valeur par défaut : ``5s``

.. confval:: MaxTransfersIn

   Le nombre maximum autorisé de transferts entrants simultanés. Illimité par défaut.

.. confval:: MaxTransfersOut

   Le nombre maximum autorisé de transferts sortants simultanés. Illimité par défaut.

Section ``[security]``
======================

La section ``[security]`` regroupe les options qui protègent l'authentification
contre les tentatives répétées (interface web, API REST, point d'accès de
débogage, serveurs de transfert de tous les protocoles).

Les échecs d'authentification sont comptés par point d'entrée, par compte et par
adresse IP du client. Lorsque le nombre maximum d'échecs est atteint, les
nouvelles tentatives de ce compte depuis cette adresse sont refusées pendant une
durée donnée, même avec des identifiants valides ; le même compte reste
utilisable depuis les autres adresses. La réponse est alors identique à celle
d'identifiants invalides, et le blocage est consigné dans les journaux. Une
authentification réussie remet le compteur à zéro.

Pour se protéger d'une adresse qui essaie quelques mots de passe sur de nombreux
comptes, les échecs sont aussi comptés par point d'entrée et par adresse, quel
que soit le compte, avec un seuil plus élevé. Une fois ce seuil atteint, toutes
les tentatives depuis cette adresse sont refusées. Ce compteur n'est pas remis à
zéro par une authentification réussie. Les adresses IPv6 sont regroupées par
préfixe /64. Les blocages suivent les mêmes durées que ceux par compte.

.. confval:: MaxAuthFailures

   Le nombre d'échecs, pour un même compte depuis une même adresse, au-delà
   duquel les nouvelles tentatives sont temporairement refusées. La valeur
   ``0`` désactive ce compteur.

   Valeur par défaut : ``5``

.. confval:: MaxAuthFailuresPerHost

   Le nombre d'échecs depuis une même adresse, tous comptes confondus, au-delà
   duquel les nouvelles tentatives depuis cette adresse sont temporairement
   refusées. Lorsque de nombreux utilisateurs partagent une même adresse (NAT,
   proxy), ce seuil doit être augmenté en conséquence. La valeur ``0``
   désactive ce compteur.

   Valeur par défaut : ``25``

.. confval:: AuthFailureWindow

   La durée au terme de laquelle les échecs sont oubliés si aucun nouvel échec
   ne survient. Les unités de temps acceptées sont : "ns", "us" (ou "µs"),
   "ms", "s", "m", "h".

   Valeur par défaut : ``5m``

.. confval:: AuthLockDuration

   La durée pendant laquelle les nouvelles tentatives sont refusées une fois le
   nombre maximum d'échecs atteint. Cette durée double à chaque nouveau blocage.

   Valeur par défaut : ``1m``

.. confval:: AuthMaxLockDuration

   La durée maximale d'un blocage.

   Valeur par défaut : ``30m``

Section ``[analytics]``
=======================

La section ``[analytics]`` regroupe les options des mesures que Gateway prend
sur elle-même pour le tableau de bord et SNMP : la place libre des volumes qui
portent les dossiers locaux des transferts (ses propres dossiers, ceux des
serveurs et des règles, la partie fixe des destinations des tâches, les
dossiers des transferts des sept derniers jours), et le relevé du premier
niveau de chacun de ces dossiers (nombre et taille de ses fichiers).

Le relevé découvre aussi les dossiers qu'aucun objet ne référence : il lit les
sous-dossiers de la racine de la passerelle, de chaque dossier situé entre elle
et un dossier connu, et de la racine de chaque serveur, et signale ceux qui ne
sont ni connus ni au-dessus d'un dossier connu (la racine d'un serveur
supprimé, le dossier local d'une règle supprimée, un dossier créé à la main).
Ces dossiers apparaissent dans la mesure avec le rôle « hors configuration »,
leurs fichiers comptés à toute profondeur ; ils en sortent quand ils
disparaissent du disque ou qu'un objet les référence de nouveau. Un dossier
trouvé qui est le dossier local ou temporaire d'une règle sous la racine d'un
serveur, là où les transferts de ce serveur déposent leurs fichiers, est
rattaché à cette règle. Rien n'est lu au-dessus de la racine de la passerelle
ni d'une racine déclarée hors d'elle, et rien n'est jamais supprimé ni déplacé.

.. confval:: DiskMeasurePeriod

   L'intervalle entre deux mesures de la place libre des volumes. Les unités de
   temps acceptées sont : "ns", "us" (ou "µs"), "ms", "s", "m", "h".

   Valeur par défaut : ``30s``

.. confval:: DiskSurveyPeriod

   L'intervalle entre deux relevés des dossiers. Un relevé lit le premier niveau
   de chaque dossier présent, jamais ses sous-dossiers, et ne dépasse pas un
   cinquième de cet intervalle : un dossier qu'il n'a pas eu le temps de lire
   l'est au relevé suivant. Un dossier qui apparaît entre deux relevés (au
   démarrage, ou à l'ajout d'un serveur ou d'une règle) est relevé dès la
   mesure qui le trouve, sans attendre le relevé suivant.

   Valeur par défaut : ``5m``

.. confval:: DiskSurveyMaxEntries

   Le nombre d'entrées lues dans un dossier avant que le relevé s'arrête et
   indique « plus de » ce nombre de fichiers.

   Valeur par défaut : ``10000``
