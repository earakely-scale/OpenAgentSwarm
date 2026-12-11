---------------- MODULE faulty_first_s1 -----------------
STATE_1 == 
/\ sigs = {}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "Init"]
/\ notices = <<>>
/\ serving = {}
/\ signedBy = {}


STATE_2 == 
/\ sigs = {}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultyNotice", m |-> "f1", t |-> "s1", root |-> "true", leaf |-> TRUE]
/\ notices = <<[target |-> "s1", root |-> "true", leaf |-> TRUE]>>
/\ serving = {}
/\ signedBy = {}


STATE_3 == 
/\ sigs = {}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultyNotice", m |-> "f1", t |-> "s2", root |-> "true", leaf |-> TRUE]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {}


STATE_4 == 
/\ sigs = {}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultyNotice", m |-> "f1", t |-> "s2", root |-> "true", leaf |-> TRUE]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {}


STATE_5 == 
/\ sigs = {<<"h3", "s1">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestSign", m |-> "h3"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h3"}


STATE_6 == 
/\ sigs = {<<"h3", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultySign", m |-> "f1", t |-> "s2"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h3"}


STATE_7 == 
/\ sigs = {<<"h3", "s1">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultySign", m |-> "f1", t |-> "s1"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h3"}


STATE_8 == 
/\ sigs = {<<"h2", "s1">>, <<"h3", "s1">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestSign", m |-> "h2"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h2", "h3"}


STATE_9 == 
/\ sigs = {<<"h2", "s1">>, <<"h3", "s1">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestServe", s |-> "s1"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s1"}
/\ signedBy = {"h2", "h3"}


STATE_10 == 
/\ sigs = {<<"h1", "s1">>, <<"h2", "s1">>, <<"h3", "s1">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestSign", m |-> "h1"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s1"}
/\ signedBy = {"h1", "h2", "h3"}


STATE_11 == 
/\ sigs = {<<"h1", "s1">>, <<"h2", "s1">>, <<"h3", "s1">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "s1"
/\ step = [a |-> "RelayFollow"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s1"}
/\ signedBy = {"h1", "h2", "h3"}


STATE_12 == 
/\ sigs = {<<"h1", "s1">>, <<"h2", "s1">>, <<"h3", "s1">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "s1"
/\ relayHost = "s1"
/\ step = [a |-> "BridgesFollow"]
/\ notices = << [target |-> "s1", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s1"}
/\ signedBy = {"h1", "h2", "h3"}


=================================================
