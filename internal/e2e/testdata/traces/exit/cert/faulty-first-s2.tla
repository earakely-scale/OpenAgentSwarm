---------------- MODULE faulty_first_s2 -----------------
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
/\ step = [a |-> "FaultyNotice", m |-> "f1", t |-> "s2", root |-> "true", leaf |-> TRUE]
/\ notices = <<[target |-> "s2", root |-> "true", leaf |-> TRUE]>>
/\ serving = {}
/\ signedBy = {}


STATE_3 == 
/\ sigs = {}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultyNotice", m |-> "f1", t |-> "s2", root |-> "true", leaf |-> TRUE]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {}


STATE_4 == 
/\ sigs = {<<"h2", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestSign", m |-> "h2"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h2"}


STATE_5 == 
/\ sigs = {<<"h2", "s2">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultySign", m |-> "f1", t |-> "s2"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h2"}


STATE_6 == 
/\ sigs = {<<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestSign", m |-> "h3"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h2", "h3"}


STATE_7 == 
/\ sigs = {<<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "FaultySign", m |-> "f1", t |-> "s1"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h2", "h3"}


STATE_8 == 
/\ sigs = {<<"h1", "s2">>, <<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestSign", m |-> "h1"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {}
/\ signedBy = {"h1", "h2", "h3"}


STATE_9 == 
/\ sigs = {<<"h1", "s2">>, <<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "none"
/\ step = [a |-> "HonestServe", s |-> "s2"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s2"}
/\ signedBy = {"h1", "h2", "h3"}


STATE_10 == 
/\ sigs = {<<"h1", "s2">>, <<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "s2"
/\ step = [a |-> "RelayFollow"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s2"}
/\ signedBy = {"h1", "h2", "h3"}


STATE_11 == 
/\ sigs = {<<"h1", "s2">>, <<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "none"
/\ relayHost = "s2"
/\ step = [a |-> "FaultyNotice", m |-> "f1", t |-> "s2", root |-> "true", leaf |-> TRUE]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s2"}
/\ signedBy = {"h1", "h2", "h3"}


STATE_12 == 
/\ sigs = {<<"h1", "s2">>, <<"h2", "s2">>, <<"h3", "s2">>, <<"f1", "s1">>, <<"f1", "s2">>}
/\ bridgeHost = "s2"
/\ relayHost = "s2"
/\ step = [a |-> "BridgesFollow"]
/\ notices = << [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE],
   [target |-> "s2", root |-> "true", leaf |-> TRUE] >>
/\ serving = {"s2"}
/\ signedBy = {"h1", "h2", "h3"}


=================================================
