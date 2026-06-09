package com.starci.cluster;

import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;

/**
 * HTTP cluster-client over a Redis Cluster, exposing the same contract as the
 * TypeScript / C# / Go variants: /health, /set/{key}, /get/{key}, /slot/{key},
 * /cluster/info, /cluster/nodes.
 */
@SpringBootApplication
public class ClusterClientApplication {
    public static void main(String[] args) {
        SpringApplication.run(ClusterClientApplication.class, args);
    }
}
