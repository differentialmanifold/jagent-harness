package io.github.differentialmanifold.jagentharness.store.jdbc;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.IOException;
import java.sql.Connection;
import java.sql.SQLException;
import java.util.*;
import javax.sql.DataSource;
import org.springframework.core.io.*;
import org.springframework.dao.DataAccessException;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.datasource.init.DatabasePopulatorUtils;
import org.springframework.jdbc.datasource.init.ResourceDatabasePopulator;

/** Initializes bundled schemas; custom schemas remain managed by the host application. */
public class JdbcSchemaInitializer {
    private final DataSource dataSource;
    private final JdbcStoreProperties properties;
    private final ResourceLoader resources;
    private final Resource explicitSchema;

    public JdbcSchemaInitializer(DataSource dataSource) {
        this(dataSource, new JdbcStoreProperties(), new DefaultResourceLoader());
    }

    public JdbcSchemaInitializer(DataSource dataSource, Resource schemaResource) {
        this.dataSource = dataSource;
        this.properties = new JdbcStoreProperties();
        this.resources = new DefaultResourceLoader();
        this.explicitSchema = Objects.requireNonNull(schemaResource);
    }

    public JdbcSchemaInitializer(
            DataSource dataSource, JdbcStoreProperties properties, ResourceLoader resources) {
        this.dataSource = dataSource;
        this.properties = properties;
        this.resources = resources;
        this.explicitSchema = null;
    }

    public void initialize() {
        if (!properties.isInitializeSchema()) return;
        ResourceDatabasePopulator populator = new ResourceDatabasePopulator();
        populator.setSqlScriptEncoding("UTF-8");
        if (explicitSchema != null) {
            populator.addScript(explicitSchema);
        } else if (!properties.getSchemaLocations().isEmpty()) {
            for (String location : properties.getSchemaLocations())
                populator.addScript(resources.getResource(location));
        } else {
            populator.addScript(
                    resources.getResource(
                            "classpath:db/jagent-harness/schema-" + platform() + ".sql"));
        }
        DatabasePopulatorUtils.execute(populator, dataSource);
        if (explicitSchema == null && properties.getSchemaLocations().isEmpty()) {
            initializeInboxActivity(new JdbcTemplate(dataSource));
        }
    }

    private static boolean hasVisibleTurn(JdbcTemplate db) {
        String[] columns =
                db.queryForRowSet("select * from personal_inbox where 1=0")
                        .getMetaData()
                        .getColumnNames();
        return Arrays.stream(columns).anyMatch("visible_turn"::equalsIgnoreCase);
    }

    /** Upgrade existing inboxes in bounded batches. New writes set the marker with the status. */
    private static void initializeInboxActivity(JdbcTemplate db) {
        if (!hasVisibleTurn(db)) {
            try {
                db.execute("alter table personal_inbox add column visible_turn smallint");
            } catch (DataAccessException error) {
                if (!hasVisibleTurn(db)) throw error; // Another initializer may have added it.
            }
        }
        db.execute(
                "create index if not exists ix_personal_inbox_outcome on personal_inbox"
                        + "(visible_turn, application_id, session_id, created_at desc, message_id desc, status)");
        db.update(
                "update personal_inbox set visible_turn=0 where visible_turn is null and status not in ('DONE','FAILED')");
        ObjectMapper json = new ObjectMapper();
        while (true) {
            List<Object[]> batch =
                    db.query(
                            "select application_id, message_id, status, body_json from personal_inbox where visible_turn is null limit 100",
                            (rs, row) -> {
                                try {
                                    String source =
                                            json.readTree(rs.getString("body_json"))
                                                    .path("source")
                                                    .asText();
                                    return new Object[] {
                                        JdbcPersonalAgentStore.visibleTurn(
                                                rs.getString("status"), source),
                                        rs.getString("application_id"),
                                        rs.getString("message_id")
                                    };
                                } catch (IOException e) {
                                    throw new SQLException("Cannot read inbox source", e);
                                }
                            });
            if (batch.isEmpty()) return;
            db.batchUpdate(
                    "update personal_inbox set visible_turn=? where application_id=? and message_id=? and visible_turn is null",
                    batch);
        }
    }

    private String platform() {
        String name =
                properties.getPlatform() == null
                        ? "auto"
                        : properties.getPlatform().trim().toLowerCase(Locale.ROOT);
        if ("auto".equals(name)) {
            try (Connection connection = dataSource.getConnection()) {
                name = connection.getMetaData().getDatabaseProductName().toLowerCase(Locale.ROOT);
            } catch (SQLException e) {
                throw new IllegalStateException("Cannot detect the database platform", e);
            }
        }
        if (!Arrays.asList("sqlite", "h2", "postgresql").contains(name)) {
            throw new IllegalStateException(
                    "No bundled schema for database '"
                            + name
                            + "'. Set harness.store.jdbc.schema-locations to compatible SQL scripts, or set "
                            + "harness.store.jdbc.initialize-schema=false and manage the schema in your application.");
        }
        return name;
    }
}
