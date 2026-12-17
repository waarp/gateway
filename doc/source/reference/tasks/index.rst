.. _reference-tasks:

###########
Traitements
###########

Lors de l'ajout d'une règle, les traitements de la règle doivent être fournis
avec leurs arguments sous forme d'un objet JSON. Cet objet JSON contient les
attributs suivants :

* ``type`` (*string*) - Le type de traitement (voir liste ci-dessous).
* ``args`` (*object*) - Les arguments du traitement en format JSON. La structure
  de cet objet JSON dépend du type du traitement.
* ``condition`` (*string*) - *Optionnel*. La condition d'exécution du
  traitement (voir :ref:`reference-tasks-conditions`). Sans condition, le
  traitement est toujours exécuté.

**Exemple**

.. code-block:: json

   {
     "type": "COPY",
     "args": {
       "path": "/backup"
     }
   }

.. _reference-tasks-list:

Liste des traitements
=====================

.. toctree::
   :maxdepth: 1

   copy
   copyrename
   delete
   remotedelete
   exec
   execmove
   execoutput
   move
   moverename
   rename
   transfer
   preregister
   sendmessage
   setinfo
   transcode
   transcode_reformat
   reformat
   change_newline
   archive
   extract
   icap
   email
   encrypt
   decrypt
   sign
   verify
   encrypt_sign
   decrypt_verify
   updateconf
   chmod


.. _reference-tasks-conditions:

Conditions d'exécution
======================

Un traitement peut porter une condition : il n'est exécuté que si elle est
remplie pour le transfert en cours. Quand elle ne l'est pas, le traitement est
sauté et la chaîne continue avec le traitement suivant ; ce n'est pas une
erreur.

**Exemple** : supprimer le fichier seulement si c'est un fichier temporaire.

.. code-block:: json

   {
     "type": "DELETE",
     "condition": "glob(#TRUEFILENAME#, \"*.tmp\")"
   }

Une condition est une expression qui donne vrai ou faux. Elle compare les
:ref:`marqueurs de substitution <reference-tasks-substitutions>` (y compris les
infos de transfert ``#TI_<nom_de_clé>#``) à des valeurs.

.. important::

   Dans une condition, un marqueur s'écrit **sans guillemets** :
   ``#TRUEFILENAME# == "a.csv"``, et non ``"#TRUEFILENAME#" == "a.csv"``. La
   valeur du marqueur est lue comme une donnée du transfert ; elle n'est
   jamais interprétée comme un morceau de l'expression.

**Valeurs**

.. list-table::
   :header-rows: 1
   :widths: 35 65

   * - Écriture
     - Signification
   * - ``#MARQUEUR#``, ``#TI_<nom_de_clé>#``
     - La valeur d'un marqueur, écrite sans guillemets
   * - ``"texte"``, ``'texte'``
     - Un texte ; ``\"``, ``\'``, ``\\`` et ``\n`` s'y écrivent avec une barre
       oblique inverse
   * - ```texte```
     - Un texte entre accents graves, pris tel quel, sur une ou plusieurs
       lignes : commode pour une expression régulière (```\d{8}```)
   * - ``1000``, ``1_000``, ``1.5``, ``1e6``, ``0x1F``
     - Un nombre
   * - ``true``, ``false``
     - Vrai, faux
   * - ``nil``
     - Aucune valeur : une info de transfert absente
   * - ``["a", "b"]``
     - Une liste, pour ``in``

**Opérateurs et fonctions**

.. list-table::
   :header-rows: 1
   :widths: 35 65

   * - Écriture
     - Signification
   * - ``==``, ``!=``
     - Égal, différent
   * - ``<``, ``<=``, ``>``, ``>=``
     - Comparaison de nombres, ou de textes caractère par caractère (les
       majuscules avant les minuscules)
   * - ``and`` ou ``&&``
     - Les deux conditions sont remplies
   * - ``or`` ou ``||``
     - L'une des conditions au moins est remplie
   * - ``not`` ou ``!``
     - La condition qui suit n'est pas remplie (voir l'ordre de priorité)
   * - ``( … )``
     - Regroupe ce qui se calcule d'abord
   * - ``contains``, ``startsWith``, ``endsWith``
     - Le texte contient, commence par, finit par
   * - ``matches``
     - Le texte correspond à une expression régulière (syntaxe RE2 de Go ;
       ``(?i)`` en tête du motif ignore la casse)
   * - ``in [..., ...]``
     - La valeur est l'une de celles de la liste
   * - ``not in``, ``not contains``, ``not startsWith``, ``not endsWith``,
       ``not matches``
     - Le contraire de l'opérateur
   * - ``+``, ``-``, ``*``, ``/``, ``%``
     - Addition, soustraction, multiplication, division, reste de la
       division ; ``+`` met aussi deux textes bout à bout
   * - ``**`` ou ``^``
     - Puissance
   * - ``(valeur ?? défaut)``
     - La valeur, ou le défaut quand elle est absente (info de transfert
       manquante) ; suivie d'un autre opérateur, elle se met entre parenthèses
   * - ``condition ? a : b``, ``if condition { a } else { b }``
     - ``a`` si la condition est remplie, ``b`` sinon
   * - ``glob(valeur, "motif")``
     - Le texte correspond au motif : ``*`` pour une suite de caractères,
       ``?`` pour un caractère, ``[a-z]`` pour un caractère de l'intervalle ;
       ``*`` et ``?`` ne franchissent pas un ``/``
   * - ``len(valeur)``
     - La longueur du texte
   * - ``lower(valeur)``, ``upper(valeur)``
     - Le texte en minuscules, en majuscules
   * - ``trim(valeur)``
     - Le texte sans ses espaces de début et de fin
   * - ``valeur | fonction()``
     - Une autre écriture de ``fonction(valeur)``, qui s'applique à tout ce qui
       la précède : ``#RULE# | lower() == "factures"``
   * - ``== nil``, ``!= nil``
     - L'info de transfert est absente, présente

**Ordre de priorité**

Sans parenthèses, les opérateurs se calculent dans l'ordre suivant, du premier
au dernier ; à rang égal, de gauche à droite. Dans le doute, des parenthèses
rendent l'ordre explicite.

.. list-table::
   :header-rows: 1
   :widths: 8 47 45

   * - Rang
     - Opérateurs
     - À savoir
   * - 1
     - ``??``
     - Suivi d'un autre opérateur, se met entre parenthèses :
       ``(#TI_lot# ?? "") != ""``
   * - 2
     - ``**``, ``^``
     - De droite à gauche : ``2 ** 3 ** 2`` vaut ``2 ** 9``
   * - 3
     - ``-`` et ``+`` devant une valeur
     - ``-2 ** 2`` vaut ``-4``
   * - 4
     - ``*``, ``/``, ``%``
     -
   * - 5
     - ``not``, ``!``
     - Ne portent que sur la valeur qui suit : écrire
       ``not (#RULE# == "a")`` ; ``not #RULE# == "a"`` est refusé
   * - 6
     - ``+``, ``-``
     -
   * - 7
     - ``==``, ``!=``, ``<``, ``<=``, ``>``, ``>=``, ``in``, ``matches``,
       ``contains``, ``startsWith``, ``endsWith`` et leurs formes en ``not``
     -
   * - 8
     - ``and``, ``&&``
     - ``a or b and c`` se lit ``a or (b and c)``
   * - 9
     - ``or``, ``||``
     -
   * - 10
     - ``|``
     - S'applique à tout ce qui précède : ``#RULE# == "a" | lower()`` est
       refusé
   * - 11
     - ``? :``, ``if … else``
     - Se calcule en dernier

**Exemples**

.. code-block:: text

   #FILESIZE# > 1000000
   #RULE# == "factures" and #FILEEXTENSION# in [".csv", ".txt"]
   #TI_encodage# != nil and lower(#TI_encodage#) != "utf-8"
   not (#TRUEFILENAME# matches "^tmp_.*")
   #TRUEFILENAME# matches `^\d{8}_.*\.csv$`
   (#TI_lot# ?? "") != ""
   (#RULE# == "factures" or #RULE# == "avoirs") and #FILESIZE# > 0

Les comparaisons de textes distinguent les majuscules des minuscules. Pour ne
pas les distinguer : ``lower(#TRUEFILENAME#) == "factures.csv"``, ou
``(?i)`` en tête d'un motif ``matches``.

Les marqueurs ``#FILESIZE#`` et ``#TRANSFERID#`` sont des nombres : ils se
comparent à un nombre (``#FILESIZE# > 1000``), pas à un texte. Une info de
transfert garde le type avec lequel elle a été enregistrée (texte, nombre ou
booléen). Les autres marqueurs sont des textes.

La condition est vérifiée à l'enregistrement de la règle : une condition
illisible, qui ne donne pas vrai ou faux, ou qui cite un marqueur inconnu est
refusée avec un message qui dit quoi corriger. Une condition ne peut pas
dépasser 1000 octets.

Certaines erreurs ne peuvent être connues qu'au moment du transfert, par exemple
la comparaison à un nombre d'une info de transfert absente ou qui contient un
texte. Dans ce cas, le traitement n'est pas exécuté, le transfert passe en
erreur, et le détail de l'erreur cite la condition. Pour une info de transfert
qui peut manquer, tester d'abord sa présence :
``#TI_lot# != nil and #TI_lot# > 3``.

Dans les traitements d'erreur, une condition qui ne peut pas être calculée
n'arrête pas la chaîne : le traitement est sauté, le journal le dit au niveau
``ERROR``, et les traitements d'erreur suivants s'exécutent.

Une condition ne contient ni commentaire, ni variable, ni d'autre fonction que
celles du tableau (aucune conversion comme ``int()`` ou ``string()``, aucune
date courante). Elle ne lit pas l'intérieur d'une valeur (un caractère par son
rang, une partie du texte, une plage ``1..5``), et ne compare pas un nombre à un
texte : ``#FILESIZE# == "10"`` est refusé.

Quand un traitement est sauté parce que sa condition n'est pas remplie, le
journal le dit au niveau ``DEBUG``.

.. warning::

   Tout marqueur qui reprend un nom ou un chemin de fichier, une info de
   transfert, une date du fichier d'origine, un message d'erreur ou
   l'identifiant protocolaire du transfert porte une valeur que le partenaire
   choisit ou influence ; selon le protocole, c'est aussi le cas de la taille
   annoncée du fichier (``#FILESIZE#``). Un traitement de contrôle (analyse
   antivirale, vérification de signature…) ne devrait donc être conditionné que
   par une donnée que le partenaire ne choisit pas, comme la règle (``#RULE#``)
   ou son identité authentifiée (``#REMOTEHOST#``, ``#REQUESTERHOST#``).

.. _reference-tasks-substitutions:

Substitutions
=============

Les valeurs fournies dans l'objet ``args`` peuvent contenir des substitutions.

Les marqueurs de substitutions sont délimités par des signes dièse (``#``), et
sont valorisés au moment de l'exécution du traitement par les données
correspondant au transfert.

Les substitutions disponibles sont les suivantes :

============================= =============
Marqueur                      Signification
============================= =============
``#TRUEFULLPATH#``            Le chemin réel du fichier sur le disque
``#TRUEFILENAME#``            Le nom réel du fichier sur le disque
``#BASEFILENAME#``            Le nom du fichier sur disque (sans extension)
``#FILEEXTENSION#``           L'extension du fichier (avec le point inclus, ex: ``.txt``)
``#ORIGINALFULLPATH#``        Le chemin d'origine du fichier avant le transfert
``#ORIGINALFILENAME#``        Le nom d'origine du fichier avant le transfert
``#FILESIZE#``                La taille du fichier
``#HOMEPATH#``                Le dossier racine de la Gateway. Ce chemin est toujours
                              absolu.
``#INPATH#``                  Le dossier de réception. Ce chemin est toujours absolu.
``#OUTPATH#``                 Le dossier d'envoi. Ce chemin est toujours absolu.
``#WORKPATH#``                Le dossier temporaire de réception. Ce chemin est toujours absolu.
``#RULE#``                    La règle utilisée par le transfert
``#DATE#``                    La date (au format ``AAAAMMJJ``) au moment de l'exécution
                              de la tâche
``#HOUR#``                    L'heure (au format ``HHMMSS``) au moment de l'exécution
                              de la tâche
``#TIMESTAMP(format)#``       Un timestamp du moment d'exécution des tâches.
                              Le format du timestamp est personnalisable (voir section ci-dessous)
``#STARTTIMESTAMP(format)#``  Un timestamp du début du transfert.
                              Le format du timestamp est personnalisable (voir section ci-dessous)
``ORIGINALFILEATIME(format)`` Un timestamp de la date du dernier accès au fichier original.
                              En réception, cette information doit avoir été communiquée
                              par le partenaire via la *transfer info* ``__fileATime__``.
                              Le format du timestamp est personnalisable (voir section ci-dessous)
``ORIGINALFILEBTIME(format)`` Un timestamp de la date de création du fichier original.
                              En réception, cette information doit avoir été communiquée
                              par le partenaire via la *transfer info* ``__fileBTime__``.
                              Le format du timestamp est personnalisable (voir section ci-dessous)
``ORIGINALFILEMTIME(format)`` Un timestamp de la date de dernière modification du fichier original.
                              En réception, cette information doit avoir été communiquée
                              par le partenaire via la *transfer info* ``__fileMTime__``.
                              Le format du timestamp est personnalisable (voir section ci-dessous)
``#REMOTEHOST#``              L'identifiant du partenaire distant
``#LOCALHOST#``               L'identifiant du partenaire local
``#TRANSFERID#``              L'identifiant local du transfert en base de données
``#REMOTETRANSFERID#``        L'identifiant protocolaire du transfert
``#REQUESTERHOST#``           L'identifiant du partenaire qui a demandé le transfert
``#REQUESTEDHOST#``           L'identifiant du partenaire qui a reçu la demande de
                              transfert
``#FULLTRANSFERID#``          Un identifiant "étendu" pour le transfert (de la forme
                              ``identifiantDeTransfert_idClient_idServeur``)
``#ERRORMSG#``                Message d'erreur (dans les traitements d'erreur)
``#ERRORCODE#``               Code d'erreur R66 sous forme d'un caractère simple
============================= =============

En plus de ces marqueurs standards, il est également possible de référencer les
:term:`infos de transfert` dans la définition d'un traitement. Pour ce faire,
le marqueur à utiliser est le suivant:

``#TI_<nom_de_clé>#`` où ``<nom_de_clé>`` est remplacée par le nom de la clé souhaitée.

À l'exécution, ce marqueur sera alors substitué par la valeur associée à la clé
renseignée.

Les clés que Waarp Gateway réserve (``__followID__``, ``__clientTransFreetext__``…)
se lisent de même, par exemple ``#TI___followID__#`` ; leur liste est dans
:ref:`reference-transfer-info`.

Ces valeurs de substitutions sont également disponibles pour les programmes externes
appelés par les tâches EXEC sous forme de variables d'environnement. Ces variables
d'environnement ont la forme ``WAARP_<nom_de_variable>`` sans les dièses ``#``
(ex: ``WAARP_TRANSFERID``).

Par ailleurs, Waarp Gateway met à disposition des programmes externes les variables
d'environnement ``WAARP_CONFIG_FILE`` et ``WAARP_CONFIG_DIR`` contenant, respectivement,
le chemin du fichier de configuration de Waarp Gateway, et le dossier parent de ce fichier.

.. note::

   Les variables normalement personnalisables ne le sont plus lorsqu'elles sont
   passées en variables d'environnement.

   En conséquence, les variables de timestamp à format variables décrites
   ci-dessus sont disponibles sous les noms ``WAARP_<nom_de_variable>``
   (sans format) et la date sera toujours au format ISO-8601.

.. _ref-timestamp-format:

Formatage des *timestamps*
==========================

La table suivante indique les correspondance entre les différents tokens constituant
un format de *timestamp*, et leurs valeurs de remplacement une fois résolus.

À noter que tout caractère d'un format ne faisant pas partie d'un token sera
laissé inchangé. Par exemple, si un format de timestamp contient le caractère
*underscore* (``_``), celui-ci ne correspondant à aucun token dans la liste
ci-dessous, il sera donc laissé tel quel dans le timestamp final.

Noter que aucun format n'est spécifié avec une variable de timestamps, le format
par défaut ``YYYY-MM-DD_HHmmss`` est utilisé.

.. table::
   :widths: 30 10 20 60

   +------------------------+-------+------------------+--------------------------------------------+
   | Unité de temps         | Token | Valeur           | Description                                |
   +========================+=======+==================+============================================+
   | **Année**              | YYYY  | 2025             | Numéro d'année complet                     |
   |                        +-------+------------------+--------------------------------------------+
   |                        | YY    | 25               | Numéro d'année abrégé                      |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Mois**               | MMMM  | January          | Nom complet du mois                        |
   |                        +-------+------------------+--------------------------------------------+
   |                        | MMM   | Jan              | Nom abrégé du mois                         |
   |                        +-------+------------------+--------------------------------------------+
   |                        | MM    | 01..12           | Numéro de mois (2 caractères)              |
   |                        +-------+------------------+--------------------------------------------+
   |                        | M     | 1..12            | Numéro de mois                             |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Jour**               | DD    | 01..31           | Numéro du jour (2 caractères)              |
   |                        +-------+------------------+--------------------------------------------+
   |                        | D     | 1..31            | Numéro du jour                             |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Jour de la semaine** | dddd  | Monday           | Nom complet du jour de la semaine          |
   |                        +-------+------------------+--------------------------------------------+
   |                        | ddd   | Mon              | Nom abrégé du jour de la semaine           |
   +------------------------+-------+------------------+--------------------------------------------+
   | **AM/PM**              | PM    | AM/PM            | Période du jour en majuscules              |
   |                        +-------+------------------+--------------------------------------------+
   |                        | pm    | am/pm            | Période du jour en minuscules              |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Heure**              | HH    | 00..23           | Heure en format 24h (2 caractères)         |
   |                        +-------+------------------+--------------------------------------------+
   |                        | hh    | 01..12           | Heure en format 12h (2 caractères)         |
   |                        +-------+------------------+--------------------------------------------+
   |                        | h     | 1..12            | Heure en format 12h                        |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Minutes**            | mm    | 00..59           | Minutes complétées (2 caractères)          |
   |                        +-------+------------------+--------------------------------------------+
   |                        | m     | 0..59            | Minutes                                    |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Secondes**           | ss    | 00..59           | Secondes (2 caractères)                    |
   |                        +-------+------------------+--------------------------------------------+
   |                        | s     | 0..59            | Secondes                                   |
   +------------------------+-------+------------------+--------------------------------------------+
   | **Fuseau horaire**     | tz    | UTC, MST, CET... | Nom du fuseau horaire                      |
   |                        +-------+------------------+--------------------------------------------+
   |                        | zz    | -06:00 .. +06:00 | Décalage du fuseau horaire avec séparateur |
   |                        +-------+------------------+--------------------------------------------+
   |                        | z     | -0600 .. +0600   | Décalage du fuseau horaire                 |
   +------------------------+-------+------------------+--------------------------------------------+

