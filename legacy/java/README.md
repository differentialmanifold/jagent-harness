# Java comparison baseline

This directory contains the previous Java host, its libraries and tests. From this directory run `mvn clean install` with a JDK, Maven and Node.js. For protocol comparison point `JAGENT_TEST_SERVER_JAR` at the resulting standalone JAR and run the Node integration test against an isolated database and state directory.

The supported host is the [Go service](../../server/README.md). The release and local launchers build independently of this directory. The comparison baseline is intended for removal in a subsequent release.
