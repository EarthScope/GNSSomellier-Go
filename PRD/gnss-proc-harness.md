We are planning to develop gns-somellier for fetching, cacheing, and other management needs of product dependencies for package specific (i.e. gipsyx vs PRIDE) PPP tasks.

This PRD outlines some of the desired interfaces and functionality for this purpose.

1. Fetch GIPSYX products from jpl servers, convert them, and store in S3 using a folder path that is defined by the date, engine, and solution quality
2. Provide the path to these products through an api that specifies the date, engine, and solution quality
3. Specifies the dependencies for gipsyx, and performs all of the above through the dependency resolver (?)
4. Stores the lockfile for individual files and the dependency in s3 as well
5. Distinguishes between the following failure modes: Files are simply not available, network errors (cant connect, corrupted/incomplete files), and software errors.
6. This should remove fetching/cacheing/validation/mounting implementation details away from the processing harness

We are going to use s3 files for mounting these folders to respective ECS fargate tasks.


### Tests

1. For a given date, solution quality, and gipsyx (for now) get everything thats needed, place it in s3
2. In a seperate process, build a client that mounts the root folder to the local file system and access the products.
3. Uses the lock file to verify that the products were completely downloaded (no corrupted files)
